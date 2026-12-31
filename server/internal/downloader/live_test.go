package downloader

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// 对真实下载器实例的集成测试（D1）。没设环境变量时跳过：
//
//	ANICAMP_LIVE_QB=http://127.0.0.1:18081 ANICAMP_LIVE_QB_USER=admin ANICAMP_LIVE_QB_PASS=...
//	ANICAMP_LIVE_ARIA2=http://127.0.0.1:16800/jsonrpc ANICAMP_LIVE_ARIA2_SECRET=...
//	ANICAMP_LIVE_SAVE=/data/archive/live-test   （下载器容器里的保存目录）
//
// 用的是知识共享协议的公开种子（Blender 基金会的 Big Buck Bunny），测完即删。
const (
	ccMagnet  = "magnet:?xt=urn:btih:dd8255ecdc7ca55fb0bbf81323d87062db1f6d1c&dn=Big+Buck+Bunny&tr=udp%3A%2F%2Fexplodie.org%3A6969&tr=wss%3A%2F%2Ftracker.webtorrent.dev"
	ccHash    = "dd8255ecdc7ca55fb0bbf81323d87062db1f6d1c"
	ccTorrent = "https://webtorrent.io/torrents/big-buck-bunny.torrent"
)

func liveSave(t *testing.T) string {
	if v := os.Getenv("ANICAMP_LIVE_SAVE"); v != "" {
		return v
	}
	return "/data/archive/live-test"
}

func waitFor(t *testing.T, timeout time.Duration, cond func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok, err := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("超时：%v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func TestLiveQBittorrent(t *testing.T) {
	url := os.Getenv("ANICAMP_LIVE_QB")
	if url == "" {
		t.Skip("没设 ANICAMP_LIVE_QB")
	}
	q := NewQBit(url, os.Getenv("ANICAMP_LIVE_QB_USER"), os.Getenv("ANICAMP_LIVE_QB_PASS"))
	ctx := context.Background()
	if err := q.Test(ctx); err != nil {
		t.Fatalf("测试连接：%v", err)
	}
	id, err := q.Add(ctx, AddRequest{Name: "Big Buck Bunny", SavePath: liveSave(t), Magnet: ccMagnet, Infohash: ccHash, Category: "anicamp"})
	if err != nil {
		t.Fatalf("添加：%v", err)
	}
	if id != ccHash {
		t.Fatalf("任务 ID = %s，应为 infohash", id)
	}
	defer func() {
		if err := q.Remove(ctx, id, true); err != nil {
			t.Errorf("删除：%v", err)
		}
	}()
	var task *Task
	waitFor(t, 30*time.Second, func() (bool, error) {
		task, err = q.Get(ctx, id)
		return err == nil, err
	})
	t.Logf("状态 %s 进度 %.3f", task.Status, task.Progress)
	if err := q.Pause(ctx, id); err != nil {
		t.Fatalf("暂停：%v", err)
	}
	waitFor(t, 30*time.Second, func() (bool, error) {
		task, err = q.Get(ctx, id)
		return err == nil && task.Status == StatusPaused, err
	})
	if err := q.Resume(ctx, id); err != nil {
		t.Fatalf("恢复：%v", err)
	}
	waitFor(t, 30*time.Second, func() (bool, error) {
		task, err = q.Get(ctx, id)
		return err == nil && task.Status != StatusPaused, err
	})
	// 拿到元数据后能列出文件（DHT / tracker 不通时可能拿不到，只记日志）
	files, _ := q.Files(ctx, id)
	t.Logf("文件清单：%v", files)
}

func TestLiveAria2(t *testing.T) {
	url := os.Getenv("ANICAMP_LIVE_ARIA2")
	if url == "" {
		t.Skip("没设 ANICAMP_LIVE_ARIA2")
	}
	a := NewAria2(url, os.Getenv("ANICAMP_LIVE_ARIA2_SECRET"))
	ctx := context.Background()
	if err := a.Test(ctx); err != nil {
		t.Fatalf("测试连接：%v", err)
	}

	// 1) 普通 HTTP 下载：走完整个生命周期，完成后能列出相对路径
	gid, err := a.Add(ctx, AddRequest{SavePath: liveSave(t), TorrentURL: "https://cdn.jsdelivr.net/npm/bangumi-data@0/package.json"})
	if err != nil {
		t.Fatalf("添加：%v", err)
	}
	var task *Task
	waitFor(t, 60*time.Second, func() (bool, error) {
		task, err = a.Get(ctx, gid)
		return err == nil && task.Status == StatusCompleted, err
	})
	files, err := a.Files(ctx, gid)
	if err != nil || len(files) != 1 || files[0] != "package.json" {
		t.Fatalf("文件清单 = %v %v", files, err)
	}
	if err := a.Remove(ctx, gid, false); err != nil {
		t.Fatalf("删除已完成的任务：%v", err)
	}
	if _, err := a.Get(ctx, gid); !errors.Is(err, ErrNotFound) {
		t.Errorf("删除后再查，应报没有这个任务：%v", err)
	}

	// 2) 种子链接：aria2 先下 .torrent，再另起一个任务（followedBy），状态要跟过去
	gid, err = a.Add(ctx, AddRequest{SavePath: liveSave(t), TorrentURL: ccTorrent})
	if err != nil {
		t.Fatalf("添加种子：%v", err)
	}
	waitFor(t, 60*time.Second, func() (bool, error) {
		files, err = a.Files(ctx, gid)
		return err == nil && len(files) > 1, err
	})
	if !strings.Contains(strings.Join(files, "\n"), "Big Buck Bunny") {
		t.Errorf("种子文件清单 = %v", files)
	}
	task, err = a.Get(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("种子任务状态 %s，%d 个文件", task.Status, len(files))
	if err := a.Pause(ctx, gid); err != nil {
		t.Fatalf("暂停：%v", err)
	}
	waitFor(t, 30*time.Second, func() (bool, error) {
		task, err = a.Get(ctx, gid)
		return err == nil && task.Status == StatusPaused, err
	})
	if err := a.Resume(ctx, gid); err != nil {
		t.Fatalf("恢复：%v", err)
	}
	waitFor(t, 30*time.Second, func() (bool, error) {
		task, err = a.Get(ctx, gid)
		return err == nil && task.Status != StatusPaused, err
	})
	if err := a.Remove(ctx, gid, true); err != nil {
		t.Fatalf("删除：%v", err)
	}
}
