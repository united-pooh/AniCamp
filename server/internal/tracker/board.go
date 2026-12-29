package tracker

import (
	"context"
	"sort"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

// 「我的追番」的四组（§8.3）。
const (
	GroupContinue = "continue" // 继续观看
	GroupReady    = "ready"    // 待看
	GroupUpdates  = "updates"  // 有更新
	GroupWaiting  = "waiting"  // 等字幕
)

// Card 是某一组里的一张海报卡。
type Card struct {
	WorkID      int64     `json:"workId"`
	Count       int       `json:"count"`       // 本组的集数（角标）
	EpisodeIDs  []int64   `json:"episodeIds"`  // 本组的集（点进作品页高亮）
	FirstEpNo   float64   `json:"firstEpNo"`   // 本组从哪一集开始
	IsNew       bool      `json:"isNew"`       // 上次打开之后才进入本组
	PlayFileID  int64     `json:"playFileId"`  // 继续观看 / 待看：直接播放的文件
	PositionSec float64   `json:"positionSec"` // 继续观看：看到哪
	DurationSec float64   `json:"durationSec"`
	Downloading int       `json:"downloading"` // 有更新：下载中的集数
	TaskPct     float64   `json:"taskPct"`     // 有更新：下载中的平均进度
	OtherGroups int       `json:"otherGroups"` // 等字幕：其他字幕组已发布的个数
	Since       time.Time `json:"since"`       // 等字幕：最早一集的播出时刻
	SortKey     time.Time `json:"-"`
}

type Board struct {
	Continue []Card `json:"continue"`
	Ready    []Card `json:"ready"`
	Updates  []Card `json:"updates"`
	Waiting  []Card `json:"waiting"`
	// Works 是上面出现过的作品，调用方不用再逐个去查
	Works []store.Work `json:"-"`
	// Doing 是全部在看的番，包括已经追平、哪一组都不在的
	Doing []store.Work `json:"-"`
}

// aired 判断一集是否已播出（D27）：有精确时刻按时刻；只有日期时按日本时间当天结束算；
// 都没有时，只有已完结作品的集算已播出。
func aired(e store.Episode, w *store.Work, now time.Time) bool {
	if e.AirAt != "" {
		if t, err := time.Parse(time.RFC3339, e.AirAt); err == nil {
			return !t.After(now)
		}
	}
	if e.AirDate != "" {
		jst := time.FixedZone("JST", 9*3600)
		return e.AirDate < now.In(jst).Format("2006-01-02")
	}
	return w.Status == "FINISHED"
}

func airTime(e store.Episode) time.Time {
	if t, err := time.Parse(time.RFC3339, e.AirAt); err == nil {
		return t
	}
	if t, err := time.ParseInLocation("2006-01-02", e.AirDate, time.FixedZone("JST", 9*3600)); err == nil {
		return t.Add(24 * time.Hour)
	}
	return time.Time{}
}

// Compute 算出某个用户的「我的追番」。seenAt 是该用户上次看过首页的时刻，用来判断「新」。
func Compute(st *store.Store, userID int64, now, seenAt time.Time) (*Board, error) {
	_, span := trace.Start(context.Background(), "算我的追番")
	defer span.Finish()
	cols, err := st.Collections(userID)
	if err != nil {
		return nil, err
	}
	airing, err := st.ListWorks(store.WorkFilter{Airing: true})
	if err != nil {
		return nil, err
	}
	candidates, err := st.ListWorks(store.WorkFilter{UserID: userID, Collection: store.ColDoing})
	if err != nil {
		return nil, err
	}
	doingWorks := candidates[:len(candidates):len(candidates)]
	for _, w := range airing {
		if c := cols[w.ID]; c.Status == "" || c.Status == store.ColWish {
			candidates = append(candidates, w)
		}
	}
	ids := make([]int64, 0, len(candidates))
	for _, w := range candidates {
		ids = append(ids, w.ID)
	}
	data, err := st.BoardData(userID, ids)
	if err != nil {
		return nil, err
	}

	type pending struct {
		card  Card
		group string
		eps   []int64
	}
	var all []pending
	var shown []store.Work
	current := map[[2]any]bool{}

	for i := range candidates {
		w := &candidates[i]
		workID := w.ID
		doing := cols[workID].Status == store.ColDoing

		var cont, ready, updates, waiting Card
		var contEps, readyEps, updEps, waitEps []int64
		var latestProg time.Time
		var pctSum float64
		otherGroups := map[string]bool{}
		passed := false // 选中的那一集后面还有看过的：有更后面的就换成它

		for _, e := range data.Episodes[workID] {
			p, hasProg := data.Progress[e.ID]
			if hasProg && p.Finished {
				passed = true
				continue
			}
			played := hasProg && p.PositionSec > 0
			fileID := data.MainFile[e.ID]
			switch {
			case doing && played && fileID > 0:
				contEps = append(contEps, e.ID)
				if p.UpdatedAt.After(latestProg) {
					latestProg = p.UpdatedAt
					cont.PlayFileID = p.FileID
					if cont.PlayFileID == 0 {
						cont.PlayFileID = fileID
					}
					cont.PositionSec, cont.DurationSec = p.PositionSec, p.DurationSec
					cont.FirstEpNo = e.EpNo
				}
			case fileID > 0 && !played:
				readyEps = append(readyEps, e.ID)
				if ready.PlayFileID == 0 || passed {
					passed = false
					ready.PlayFileID = fileID
					ready.FirstEpNo = e.EpNo
				}
				if t := airTime(e); t.After(ready.SortKey) {
					ready.SortKey = t
				}
			case fileID == 0 && doing && aired(e, w, now):
				if t, ok := data.Active[e.ID]; ok {
					updEps = append(updEps, e.ID)
					updates.Downloading++
					pctSum += t.Progress
					if updates.FirstEpNo == 0 {
						updates.FirstEpNo = e.EpNo
					}
					continue
				}
				pref := false
				for group := range data.Groups[e.ID] {
					if w.SubgroupPref == "" || group == w.SubgroupPref {
						pref = true
					} else {
						otherGroups[group] = true
					}
				}
				if pref {
					updEps = append(updEps, e.ID)
					if updates.FirstEpNo == 0 {
						updates.FirstEpNo = e.EpNo
					}
					if t := airTime(e); t.After(updates.SortKey) {
						updates.SortKey = t
					}
				} else {
					waitEps = append(waitEps, e.ID)
					if waiting.FirstEpNo == 0 {
						waiting.FirstEpNo = e.EpNo
						waiting.Since = airTime(e)
					}
					if t := airTime(e); t.After(waiting.SortKey) {
						waiting.SortKey = t
					}
				}
			}
		}
		if updates.Downloading > 0 {
			updates.TaskPct = pctSum / float64(updates.Downloading)
		}
		waiting.OtherGroups = len(otherGroups)
		cont.SortKey = latestProg

		add := func(group string, c Card, eps []int64) {
			if len(eps) == 0 {
				return
			}
			c.WorkID = workID
			c.Count = len(eps)
			c.EpisodeIDs = eps
			for _, id := range eps {
				current[[2]any{id, group}] = true
			}
			all = append(all, pending{card: c, group: group, eps: eps})
		}
		add(GroupContinue, cont, contEps)
		add(GroupReady, ready, readyEps)
		add(GroupUpdates, updates, updEps)
		add(GroupWaiting, waiting, waitEps)
		if n := len(all); n > 0 && all[n-1].card.WorkID == workID {
			shown = append(shown, *w)
		}
	}

	marks, err := st.SyncBoardMarks(userID, current, now)
	if err != nil {
		return nil, err
	}

	b := &Board{Continue: []Card{}, Ready: []Card{}, Updates: []Card{}, Waiting: []Card{}, Works: shown, Doing: doingWorks}
	for _, p := range all {
		for _, id := range p.eps {
			if since, ok := marks[[2]any{id, p.group}]; ok && since.After(seenAt) {
				p.card.IsNew = true
				break
			}
		}
		switch p.group {
		case GroupContinue:
			b.Continue = append(b.Continue, p.card)
		case GroupReady:
			b.Ready = append(b.Ready, p.card)
		case GroupUpdates:
			b.Updates = append(b.Updates, p.card)
		case GroupWaiting:
			b.Waiting = append(b.Waiting, p.card)
		}
	}
	for _, list := range [][]Card{b.Continue, b.Ready, b.Updates, b.Waiting} {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].IsNew != list[j].IsNew {
				return list[i].IsNew
			}
			return list[i].SortKey.After(list[j].SortKey)
		})
	}
	return b, nil
}
