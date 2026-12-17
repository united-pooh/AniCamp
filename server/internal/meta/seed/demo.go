package seed

import (
	"context"
	"fmt"
	"time"

	"github.com/united-pooh/anicamp/server/internal/assets"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
)

// VCBSCollection 生成 vcb-s 形态合集种子的文件清单（§5.2 / §10 验收 6）：
// 正片 + SP + NCOP/NCED + CDs + Scans，用来验证角色分流。
func VCBSCollection(title string) []string {
	return []string{
		fmt.Sprintf("[VCB-Studio] %s - 01 [1080p][HEVC-10bit].mkv", title),
		fmt.Sprintf("[VCB-Studio] %s - 02 [1080p][HEVC-10bit].mkv", title),
		fmt.Sprintf("[VCB-Studio] %s - 12 [1080p][HEVC-10bit].mkv", title),
		fmt.Sprintf("[VCB-Studio] %s - SP01 [1080p][HEVC-10bit].mkv", title),
		fmt.Sprintf("[VCB-Studio] %s - NCOP [1080p].mkv", title),
		fmt.Sprintf("[VCB-Studio] %s - NCED [1080p].mkv", title),
		"CDs/01. Track One.flac",
		"CDs/02. Track Two.flac",
		"Scans/cover_01.jpg",
		"Scans/back_02.png",
	}
}

func mainEpisodes(st *store.Store, workID int64) ([]store.Episode, error) {
	eps, err := st.ListEpisodes(workID)
	if err != nil {
		return nil, err
	}
	var out []store.Episode
	for _, e := range eps {
		if e.Type == store.EpMain {
			out = append(out, e)
		}
	}
	return out, nil
}

// DemoDownloads 预置几集已下载内容，让首页与详情页的卡片状态（已看 / 看到一半 /
// 已下载 / 多版本 / 未下载）一开始就能看到。走的是真实链路：假下载器落盘 → 入库 → 写索引。
//
// 只在首次设置后、库里还没有任何文件时调用；设置页可一键清除。
func DemoDownloads(ctx context.Context, st *store.Store, svc *tasks.Service, userID int64) error {
	works, err := st.ListWorks(store.WorkFilter{Limit: 12})
	if err != nil || len(works) == 0 {
		return err
	}
	top := works[0]
	mains, err := mainEpisodes(st, top.ID)
	if err != nil || len(mains) == 0 {
		return err
	}
	releases, err := st.ListReleasesForWork(top.ID)
	if err != nil {
		return err
	}

	// 前 3 集各下一个版本；第 3 集再下一个不同字幕组的版本（多版本并存）。
	for i := 0; i < 3 && i < len(mains); i++ {
		ep := mains[i]
		rs := releases[ep.ID]
		if len(rs) == 0 {
			continue
		}
		if _, err := svc.Create(ctx, tasks.CreateRequest{
			WorkID: top.ID, EpisodeID: ep.ID, ReleaseID: rs[0].ID, Downloader: "fake",
		}); err != nil {
			return err
		}
		if i == 2 {
			for _, r := range rs[1:] {
				if r.Subgroup == rs[0].Subgroup {
					continue
				}
				_, _ = svc.Create(ctx, tasks.CreateRequest{
					WorkID: top.ID, EpisodeID: ep.ID, ReleaseID: r.ID, Downloader: "fake",
				})
				break
			}
		}
	}

	// 找一部集数够多的作品下发 vcb-s 形态合集。
	for _, w := range works[1:] {
		eps, err := mainEpisodes(st, w.ID)
		if err != nil || len(eps) < 12 {
			continue
		}
		rels, err := st.ListReleasesForWork(w.ID)
		if err != nil || len(rels[eps[0].ID]) == 0 {
			continue
		}
		title := w.TitleRomaji
		if title == "" {
			title = w.TitleCN
		}
		_, _ = svc.Create(ctx, tasks.CreateRequest{
			WorkID: w.ID, EpisodeID: eps[0].ID, ReleaseID: rels[eps[0].ID][0].ID,
			Downloader: "fake", Collection: true, Files: VCBSCollection(title),
		})
		break
	}

	// 等任务完成并入库（假下载器默认十几秒）。
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		all, err := st.ListTasks("")
		if err != nil {
			return err
		}
		pending := 0
		for _, t := range all {
			if t.Status != string(store.TaskCompleted) && t.Status != string(store.TaskFailed) {
				pending++
			}
		}
		files, _ := st.ListFilesByWork(top.ID)
		if pending == 0 && len(files) > 0 {
			break
		}
		time.Sleep(400 * time.Millisecond)
	}

	// 进度：第 1 集已看完，第 2 集看到一半（首页「继续观看」）。
	dur := assets.Duration()
	if dur <= 0 {
		dur = 44.6
	}
	files, _ := st.ListFilesByWork(top.ID)
	fileFor := map[int64]int64{}
	for _, f := range files {
		if f.Role == store.RoleMain && fileFor[f.EpisodeID] == 0 {
			fileFor[f.EpisodeID] = f.ID
		}
	}
	if len(mains) > 0 {
		_ = st.UpsertProgress(&store.Progress{
			UserID: userID, WorkID: top.ID, EpisodeID: mains[0].ID, FileID: fileFor[mains[0].ID],
			PositionSec: dur, DurationSec: dur, Finished: true,
		})
	}
	if len(mains) > 1 {
		_ = st.UpsertProgress(&store.Progress{
			UserID: userID, WorkID: top.ID, EpisodeID: mains[1].ID, FileID: fileFor[mains[1].ID],
			PositionSec: dur * 0.46, DurationSec: dur, Finished: false,
		})
	}
	return nil
}
