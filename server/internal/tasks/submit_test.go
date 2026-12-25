package tasks

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/store"
)

type orderedFake struct {
	*downloader.Fake
	mu    sync.Mutex
	added []string
}

func (f *orderedFake) Add(ctx context.Context, r downloader.AddRequest) (string, error) {
	f.mu.Lock()
	f.added = append(f.added, r.Files[0])
	f.mu.Unlock()
	return f.Fake.Add(ctx, r)
}

// 种子清单几个一起取，但交给下载器的先后必须和下发时一样，每个任务拿到的是自己的清单。
func TestSubmitPendingKeepsOrder(t *testing.T) {
	st := newStore(t)
	root := t.TempDir()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "作品"})
	fake := &orderedFake{Fake: downloader.NewFake([]byte("x"), time.Hour)}
	svc := New(st, downloader.NewRegistry(fake), func() (string, error) { return root, nil })

	const n = 9
	var want []string
	for i := 1; i <= n; i++ {
		ep, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: int64(i), Type: store.EpMain, Sort: float64(i), EpNo: float64(i)})
		rel, _, err := st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "A", TorrentURL: fmt.Sprintf("https://x/%d.torrent", i), Infohash: fmt.Sprintf("h%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.InsertTask(&store.Task{WorkID: workID, EpisodeID: ep, ReleaseID: rel, Downloader: "fake", Status: store.TaskWaiting, SavePath: filepath.Join(root, "作品")}); err != nil {
			t.Fatal(err)
		}
		want = append(want, fmt.Sprintf("%d.torrent.mkv", i))
	}

	var mu sync.Mutex
	running, most := 0, 0
	svc.Preparse = func(ctx context.Context, url string) ([]string, string, error) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(time.Duration(30-3*(url[len("https://x/")]-'0')) * time.Millisecond) // 排在后面的反而先取完
		mu.Lock()
		running--
		mu.Unlock()
		return []string{filepath.Base(url) + ".mkv"}, "", nil
	}
	if err := svc.SubmitPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fake.added, want) {
		t.Errorf("交给下载器的顺序 = %v", fake.added)
	}
	if most < 2 || most > preparseParallel {
		t.Errorf("同时取了 %d 个种子，应在 2–%d 之间", most, preparseParallel)
	}
}
