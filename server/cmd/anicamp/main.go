// Command anicamp 是 AniCamp 服务端入口：SQLite + 元数据同步 + 下载源 + 下载器适配层 + HTTP API + 前端静态资源。
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/united-pooh/anicamp/server/internal/account"
	"github.com/united-pooh/anicamp/server/internal/api"
	"github.com/united-pooh/anicamp/server/internal/assets"
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/meta/anilist"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
	"github.com/united-pooh/anicamp/server/internal/tracker"
)

func main() {
	cfg := config.Load()
	if err := cfg.EnsureDataDir(); err != nil {
		log.Fatalf("创建数据目录失败：%v", err)
	}
	cacheDir := filepath.Join(cfg.DataDir, "cache")

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		log.Fatalf("打开数据库失败：%v", err)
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
		log.Printf("代理设置无效，暂不使用：%v", err)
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
	acct := account.New(st, bgmClient, syncer, setting("bgmToken"))

	// v0.3：切片一的 AniList 英文演示数据清空重建。
	if n, err := catalog.PurgeLegacy(st, func(id int64) error { return svc.Remove(context.Background(), id, true) }); err != nil {
		log.Printf("清理旧演示数据失败：%v", err)
	} else if n > 0 {
		log.Printf("已清理切片一的英文演示数据：%d 部作品", n)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	svc.Start(ctx)
	syncer.Start(ctx)
	trk.Start(ctx)
	acct.Start(ctx, func() int64 {
		id, _ := st.FirstUserID()
		return id
	})

	srv := api.New(api.Deps{
		Config: cfg, Store: st, Reg: reg, Tasks: svc, Hub: hub, Status: status,
		Syncer: syncer, Sources: sources, Tracker: trk, Bgm: bgmClient, Media: mediaSvc, Account: acct,
	})
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("AniCamp 已启动：http://localhost%s （数据 %s，前端 %s）", cfg.Listen, cfg.DataDir, cfg.WebDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("监听失败：%v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

type archiveRootError struct{}

func (archiveRootError) Error() string {
	return "尚未设置归档根目录，请先完成首次设置"
}

var errArchiveRootUnset = archiveRootError{}
