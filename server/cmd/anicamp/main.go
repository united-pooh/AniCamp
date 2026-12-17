// Command anicamp 是 AniCamp 服务端入口：SQLite + 下载器适配层 + HTTP API + 前端静态资源。
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/united-pooh/anicamp/server/internal/api"
	"github.com/united-pooh/anicamp/server/internal/assets"
	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/meta/seed"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
)

func main() {
	cfg := config.Load()
	if err := cfg.EnsureDataDir(); err != nil {
		log.Fatalf("创建数据目录失败：%v", err)
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		log.Fatalf("打开数据库失败：%v", err)
	}
	defer st.Close()

	// 假下载器始终可用：真实落盘，让主流程在没有 qB / aria2 的机器上也能走通。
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	svc.Start(ctx)

	if n, err := st.CountWorks(); err == nil && n == 0 {
		ds, err := seed.Default()
		if err != nil {
			log.Printf("读取种子数据失败：%v", err)
		} else if n, err := seed.Apply(st, ds); err != nil {
			log.Printf("写入种子数据失败：%v", err)
		} else {
			log.Printf("已写入演示种子数据：%d 部作品", n)
		}
	}

	srv := api.New(cfg, st, reg, svc)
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

func (archiveRootError) Error() string { return "尚未设置归档根目录，请先完成首次设置" }

var errArchiveRootUnset = archiveRootError{}
