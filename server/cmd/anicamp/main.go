// Command anicamp 是 AniCamp 服务端入口：SQLite + 元数据同步 + 下载源 + 下载器适配层 + HTTP API + 前端静态资源。
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/united-pooh/anicamp/server/internal/account"
	"github.com/united-pooh/anicamp/server/internal/api"
	"github.com/united-pooh/anicamp/server/internal/assets"
	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/mcpserver"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/meta/anilist"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/people"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
	"github.com/united-pooh/anicamp/server/internal/trace"
	"github.com/united-pooh/anicamp/server/internal/tracker"
)

func main() {
	cfg := config.Load()
	if err := cfg.EnsureDataDir(); err != nil {
		fatal("创建数据目录失败", err)
	}
	logs, err := logx.New(logx.Options{
		Dir: filepath.Join(cfg.DataDir, "logs"), Console: os.Stderr,
		Level: logLevel(os.Getenv("ANICAMP_LOG_LEVEL")), ForceColor: os.Getenv("ANICAMP_LOG_COLOR") == "always",
	})
	if err != nil {
		fatal("初始化日志失败", err)
	}
	defer logs.Close()
	slog.SetDefault(slog.New(logs.Handler())) // 标准库 log 的输出也会并进来
	lg := logx.L("main")
	cacheDir := filepath.Join(cfg.DataDir, "cache")

	if path := os.Getenv("ANICAMP_TRACE"); path != "" {
		stopTrace, err := trace.Open(path)
		if err != nil {
			fatal("开启 trace 失败", err)
		}
		defer stopTrace()
	}

	// 先占端口再开数据库：已经有一个在跑时，不会两个一起改同一份数据
	ln, err := listen(cfg.Listen)
	if err != nil {
		fatal("启动失败", err)
	}

	st, err := store.Open(cfg.DBPath(), store.BeforeUpgrade(func(db *sql.DB, from int) error {
		b, err := backup.New(db, cfg.BackupDir(), cfg.CustomDir()).Create(backup.Upgrade)
		if err == nil {
			lg.Info("数据库要升级，已先备份", "from", from, "name", b.Name)
		}
		return err
	}))
	if err != nil {
		fatal("打开数据库失败", err)
	}
	defer st.Close()

	setting := func(key string) func() string {
		return func() string {
			v, _ := st.GetSetting(key)
			return v
		}
	}
	globalExcludes := func() []string {
		var out []string
		_ = st.GetJSON("globalExcludes", &out)
		return out
	}

	hub := netx.NewHub()
	var proxy netx.Proxy
	_ = st.GetJSON("proxy", &proxy)
	if err := hub.SetProxy(proxy); err != nil {
		lg.Warn("代理设置无效，暂不使用", "err", err)
	}
	status := netx.NewStatusBoard()

	// 演示下载器始终可用：真实落盘，没有 qB / aria2 的机器上也能走通主流程。
	reg := downloader.NewRegistry(downloader.NewFake(assets.SampleMP4, 12*time.Second))

	svc := tasks.New(st, reg, func() (string, error) {
		root, err := st.GetSetting("archiveRoot")
		if err != nil {
			return "", err
		}
		if root == "" {
			return "", errArchiveRootUnset
		}
		return root, nil
	})
	activeDownloader := func() string {
		var d struct {
			Active string `json:"active"`
		}
		_ = st.GetJSON("downloaders", &d)
		if strings.TrimSpace(d.Active) == "" {
			return "fake"
		}
		return d.Active
	}
	svc.DefaultDownloader = activeDownloader
	svc.Preparse = func(ctx context.Context, torrentURL string) ([]string, string, error) {
		ti, err := source.FetchTorrent(ctx, hub, status, torrentURL)
		if err != nil {
			return nil, "", err
		}
		return ti.Files, ti.Infohash, nil
	}

	bgmClient := bgm.New(hub, status, setting("bgmToken"))
	bd := catalog.NewBangumiData(hub, status, cacheDir)
	syncer := catalog.NewSyncer(st, bgmClient, bd, anilist.New(hub, status))
	sources := source.NewService(st, hub, status, setting("mikanDomain"), globalExcludes)
	trk := tracker.New(st, sources, svc, activeDownloader)
	mediaSvc := media.New(st, hub, status, cacheDir, setting("tmdbKey"))
	mediaSvc.ExtraImage = sources.Mikan().OwnsImage
	mediaSvc.CustomDir = cfg.CustomDir()
	ppl, err := people.New(filepath.Join(cfg.DataDir, "people.db"), bgmClient, hub)
	if err != nil {
		fatal("打开人物数据库失败", err)
	}
	defer ppl.Close()
	acct := account.New(st, bgmClient, syncer, setting("bgmToken"))

	// v0.3：切片一的 AniList 英文演示数据清空重建。
	if n, err := catalog.PurgeLegacy(st, func(id int64) error { return svc.Remove(context.Background(), id, true) }); err != nil {
		lg.Warn("清理旧演示数据失败", "err", err)
	} else if n > 0 {
		lg.Info("已清理切片一的英文演示数据", "works", n)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	changed := make(chan struct{}, 1)
	library := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	syncer.OnImport, ppl.OnImported = library, library
	go keepLibraryFilled(ctx, changed, st, mediaSvc, ppl)
	go mediaSvc.WarmHardware()
	svc.Start(ctx)
	syncer.Start(ctx)
	trk.Start(ctx)
	acct.Start(ctx, func() int64 {
		id, _ := st.FirstUserID()
		return id
	})

	backups := backup.New(st.DB(), cfg.BackupDir(), cfg.CustomDir())
	backups.Start(ctx)
	op := ops.New(ops.Deps{Store: st, Syncer: syncer, Sources: sources, Media: mediaSvc, Tasks: svc, Backups: backups})
	mcpSrv := mcpserver.New(mcpserver.Deps{
		Store: st, Ops: op, People: ppl, Status: status, Reg: reg, Syncer: syncer, Tracker: trk, Account: acct,
		SearchBgm: bgmClient.Search, SearchMikan: sources.SearchMikan, MikanReleases: sources.ReleaseTitles, DataDir: cfg.DataDir,
	})
	srv := api.New(api.Deps{
		Config: cfg, Store: st, Reg: reg, Tasks: svc, Hub: hub, Status: status,
		Syncer: syncer, Sources: sources, Tracker: trk, Bgm: bgmClient, Media: mediaSvc, Account: acct, People: ppl, Logs: logs,
		Ops: op, Backups: backups, MCP: mcpSrv,
	})
	httpSrv := &http.Server{
		Handler:           trace.Handler(srv.Handler()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		lg.Info("AniCamp 已启动", "listen", cfg.Listen, "data", cfg.DataDir, "web", cfg.WebDir)
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fatal("服务中断", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

func listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, fmt.Errorf("%s 已经被占用，多半是另一个 AniCamp 还开着，先把它停掉", addr)
	}
	return ln, err
}

// keepLibraryFilled 在后台补库里作品的海报小图和演职员：启动后一遍，有新番入库或导入完人物数据时一遍，平时每 6 小时一遍。
func keepLibraryFilled(ctx context.Context, changed <-chan struct{}, st *store.Store, ms *media.Service, ppl *people.Service) {
	next := time.NewTimer(30 * time.Second) // 让启动时的放送表同步先跑
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
		case <-changed:
		}
		works, err := st.ListWorks(store.WorkFilter{})
		if err != nil {
			logx.L("main").Warn("读取作品列表失败", "err", err)
		}
		covers := make([]string, 0, len(works))
		credits := make([]people.LibraryWork, 0, len(works))
		for _, w := range works {
			covers = append(covers, w.CoverURL)
			credits = append(credits, people.FromWork(w))
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if n := ms.PrefetchCards(ctx, covers); n > 0 {
				logx.L("main").Info("已提前下载海报", "count", n)
			}
		})
		wg.Go(func() { ppl.FillLibrary(ctx, credits) })
		wg.Wait()
		next.Reset(6 * time.Hour)
	}
}

func logLevel(name string) slog.Level {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "DEBUG", "INFO", "WARN", "ERROR":
		return logx.ParseLevel(name)
	}
	return slog.LevelInfo
}

// fatal 记一笔错误再退出（日志器可能还没建好，所以直接写 stderr）。
func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}

type archiveRootError struct{}

func (archiveRootError) Error() string {
	return "尚未设置归档根目录，请先完成首次设置"
}

var errArchiveRootUnset = archiveRootError{}
