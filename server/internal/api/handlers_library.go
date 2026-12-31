package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
	"github.com/united-pooh/anicamp/server/internal/tracker"
)

type workDTO struct {
	store.Work
	Stat   store.WorkStat `json:"stat"`
	Lights store.Lights   `json:"lights"`
}

type episodeDTO struct {
	store.Episode
	Releases []store.Release `json:"releases"`
	Files    []store.File    `json:"files"`
	Progress *store.Progress `json:"progress"`
	Aired    bool            `json:"aired"`
	CoverURL string          `json:"coverUrl"`
}

type seriesDTO struct {
	ID       int64          `json:"id"`
	Name     string         `json:"name"`
	Locked   bool           `json:"locked"`
	Works    []workDTO      `json:"works"`
	Progress seriesProgress `json:"progress"`
}

type seriesProgress struct {
	WatchedEpisodes    int     `json:"watchedEpisodes"`
	TotalEpisodes      int     `json:"totalEpisodes"`
	DownloadedEpisodes int     `json:"downloadedEpisodes"`
	LastWorkID         int64   `json:"lastWorkId"`
	LastEpisodeID      int64   `json:"lastEpisodeId"`
	LastPositionSec    float64 `json:"lastPositionSec"`
	LastDurationSec    float64 `json:"lastDurationSec"`
	LastUpdatedAt      string  `json:"lastUpdatedAt"`
}

func todayWeekday() int {
	wd := int(time.Now().In(catalog.JST()).Weekday())
	if wd == 0 {
		wd = 7
	}
	return wd
}

func todayDate() string { return time.Now().In(catalog.JST()).Format("2006-01-02") }

func (s *Server) decorate(userID int64, works []store.Work) []workDTO {
	_, span := trace.Start(context.Background(), "补统计与收藏状态", "works", len(works))
	defer span.Finish()
	ids := make([]int64, 0, len(works))
	for _, w := range works {
		ids = append(ids, w.ID)
	}
	stats, _ := s.st.WorkStats(userID, ids)
	cols, _ := s.st.Collections(userID)
	lights, _ := s.st.Lights(userID, works, time.Now())
	out := make([]workDTO, 0, len(works))
	for _, w := range works {
		c := cols[w.ID]
		w.Collection, w.Favorite = c.Status, c.Favorite
		w.Summary = meta.PlainText(w.Summary) // 历史行可能存着来源夹带的 HTML
		w = withCustomImages(w)
		d := workDTO{Work: w, Stat: stats[w.ID], Lights: lights[w.ID]}
		d.Stat.WorkID = w.ID
		out = append(out, d)
	}
	return out
}

func (s *Server) buildSeries(series []store.Series, all []workDTO) []seriesDTO {
	bySeries := map[int64][]workDTO{}
	for _, w := range all {
		if w.SeriesID > 0 {
			bySeries[w.SeriesID] = append(bySeries[w.SeriesID], w)
		}
	}
	out := make([]seriesDTO, 0, len(series))
	for _, sr := range series {
		ws := bySeries[sr.ID]
		if len(ws) == 0 {
			continue
		}
		sort.SliceStable(ws, func(i, j int) bool { return ws[i].SortOrder < ws[j].SortOrder })
		out = append(out, seriesDTO{ID: sr.ID, Name: sr.Name, Locked: sr.Locked, Works: ws, Progress: summarizeSeries(ws)})
	}
	return out
}

func summarizeSeries(works []workDTO) seriesProgress {
	var p seriesProgress
	for _, w := range works {
		p.TotalEpisodes += w.Stat.TotalMain
		p.WatchedEpisodes += w.Stat.WatchedMain
		p.DownloadedEpisodes += w.Stat.DownloadedMain
		if w.Stat.LastUpdatedAt != "" && w.Stat.LastUpdatedAt > p.LastUpdatedAt {
			p.LastUpdatedAt = w.Stat.LastUpdatedAt
			p.LastWorkID = w.ID
			p.LastEpisodeID = w.Stat.LastEpisodeID
			p.LastPositionSec = w.Stat.LastPositionSec
			p.LastDurationSec = w.Stat.LastDurationSec
		}
	}
	return p
}

// ---- F1 首页：我的追番 + 放送日历（§8.3 / §8.4）----

type boardCardDTO struct {
	tracker.Card
	Work    workDTO  `json:"work"`
	Episode *nextDTO `json:"episode,omitempty"` // 继续观看 / 待看：点播放会放的那一集
}

type nextDTO struct {
	ID       int64   `json:"id"`
	EpNo     float64 `json:"epNo"`
	Title    string  `json:"title"`
	CoverURL string  `json:"coverUrl"`
}

// nextEpisodes 是各张卡点播放会放的那一集，按文件编号取。封面和作品页里的一样：看到一半用退出时的那一帧。
func (s *Server) nextEpisodes(userID int64, board *tracker.Board) (map[int64]*nextDTO, error) {
	var files []int64
	for _, c := range slices.Concat(board.Continue, board.Ready) {
		files = append(files, c.PlayFileID)
	}
	next, err := s.st.NextEpisodes(userID, files)
	out := make(map[int64]*nextDTO, len(next))
	for id, n := range next {
		e := n.Episode
		out[id] = &nextDTO{ID: e.ID, EpNo: e.EpNo, Title: e.Title, CoverURL: episodeCover(e, []store.File{n.File}, n.Progress)}
	}
	return out, err
}

func seenKey(userID int64) string { return "homeSeenAt:" + strconv.FormatInt(userID, 10) }

type homeDTO struct {
	*homeData
	Failing      []netx.SourceStatus `json:"failing"`
	ArchiveError string              `json:"archiveError"`
	Tracker      tracker.State       `json:"tracker"`
	Catalog      catalog.SyncState   `json:"catalog"`
}

// homeData 是首页里从库里算出来的部分。库没变、也没到 until 就一直能用。
type homeData struct {
	GeneratedAt  string          `json:"generatedAt"`
	TodayWeekday int             `json:"todayWeekday"`
	TodayDate    string          `json:"todayDate"`
	Board        json.RawMessage `json:"board"` // 这三项最大，编码好存着
	Doing        json.RawMessage `json:"doing"`
	Week         json.RawMessage `json:"week"`
	PendingCount int             `json:"pendingCount"`
	CatalogEmpty bool            `json:"catalogEmpty"`

	art     homeArt
	version int64
	until   time.Time // 到这时有新的一集开播，或者换了一天
}

type homeBoard struct {
	Continue []boardCardDTO `json:"continue"`
	Ready    []boardCardDTO `json:"ready"`
	Updates  []boardCardDTO `json:"updates"`
	Waiting  []boardCardDTO `json:"waiting"`
}

type homeDay struct {
	Weekday int       `json:"weekday"`
	Works   []workDTO `json:"works"`
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	home, err := s.home(u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, homeDTO{
		homeData: home, Failing: s.status.Failing(), ArchiveError: s.archive.Err(), Tracker: s.tracker.State(), Catalog: s.syncer.State(),
	})
}

// home 是这个用户现在的首页，上次算好的还能用就不重算。
func (s *Server) home(userID int64) (*homeData, error) {
	s.homeMu.Lock()
	defer s.homeMu.Unlock()
	version, err := s.st.Version() // 先记版本再算：算的途中有人改了，下次会重算
	if err != nil {
		return nil, err
	}
	if h := s.homes[userID]; h != nil && h.version == version && time.Now().Before(h.until) {
		return h, nil
	}
	h, err := s.computeHome(userID, time.Now())
	if err != nil {
		return nil, err
	}
	h.version = version
	s.homes[userID] = h
	return h, nil
}

// nextHomeChange 是库没有改动时首页下一次会变的时刻：有新的一集开播，或者日本那边换了一天。
func nextHomeChange(st *store.Store, now time.Time) (time.Time, error) {
	next, err := st.NextAir(now)
	y, m, d := now.In(catalog.JST()).Date()
	if midnight := time.Date(y, m, d+1, 0, 0, 0, 0, catalog.JST()); next.IsZero() || midnight.Before(next) {
		next = midnight
	}
	return next, err
}

func (s *Server) computeHome(userID int64, now time.Time) (*homeData, error) {
	seenRaw, _ := s.st.GetSetting(seenKey(userID))
	seenAt, _ := time.Parse(time.RFC3339, seenRaw)

	board, err := tracker.Compute(s.st, userID, now, seenAt)
	if err != nil {
		return nil, err
	}
	next, err := s.nextEpisodes(userID, board)
	if err != nil {
		return nil, err
	}
	airing, err := s.st.ListWorks(store.WorkFilter{Airing: true, OrderBy: "air"})
	if err != nil {
		return nil, err
	}
	// 放送表、追番卡片和在看的番大多是同一批作品，合起来只补一次
	seen := map[int64]bool{}
	var works []store.Work
	for _, wk := range slices.Concat(airing, board.Works, board.Doing) {
		if !seen[wk.ID] {
			seen[wk.ID] = true
			works = append(works, wk)
		}
	}
	// 首页不显示简介和标签，而它们占了大半：一部番还要在几处各出现一次
	for i := range works {
		works[i].Summary, works[i].Tags = "", []string{}
	}
	decorated := s.decorate(userID, works)
	calendar := decorated[:len(airing)]
	byID := map[int64]workDTO{}
	for _, d := range decorated {
		byID[d.ID] = d
	}
	wrap := func(cards []tracker.Card) []boardCardDTO {
		out := make([]boardCardDTO, 0, len(cards))
		for _, c := range cards {
			if d, ok := byID[c.WorkID]; ok {
				b := boardCardDTO{Card: c, Work: d}
				b.Episode = next[c.PlayFileID]
				out = append(out, b)
			}
		}
		return out
	}
	doing := make([]workDTO, 0, len(board.Doing))
	for _, wk := range board.Doing {
		doing = append(doing, byID[wk.ID])
	}

	// 放送日历：在看的排前面（§8.4）
	week := make([]homeDay, 0, 7)
	for d := 1; d <= 7; d++ {
		day := []workDTO{}
		for _, wk := range calendar {
			if wk.Weekday == d {
				day = append(day, wk)
			}
		}
		sort.SliceStable(day, func(i, j int) bool {
			di, dj := day[i].Collection == store.ColDoing, day[j].Collection == store.ColDoing
			if di != dj {
				return di
			}
			ti, tj := day[i].AirTime, day[j].AirTime
			if ti == "" {
				ti = "99:99"
			}
			if tj == "" {
				tj = "99:99"
			}
			if ti != tj {
				return ti < tj
			}
			return day[i].Popularity > day[j].Popularity
		})
		week = append(week, homeDay{Weekday: d, Works: day})
	}

	pending, _ := s.st.PendingSourceWorks()

	groups := homeBoard{Continue: wrap(board.Continue), Ready: wrap(board.Ready), Updates: wrap(board.Updates), Waiting: wrap(board.Waiting)}
	until, err := nextHomeChange(s.st, now)
	if err != nil {
		return nil, err
	}
	h := &homeData{
		GeneratedAt:  now.UTC().Format(time.RFC3339),
		TodayWeekday: todayWeekday(),
		TodayDate:    todayDate(),
		PendingCount: len(pending),
		CatalogEmpty: len(airing) == 0,
		until:        until,
	}
	h.art = artOf(groups, doing, week, h.TodayWeekday)
	for _, part := range []struct {
		dst *json.RawMessage
		v   any
	}{{&h.Board, groups}, {&h.Doing, doing}, {&h.Week, week}} {
		if *part.dst, err = json.Marshal(part.v); err != nil {
			return nil, err
		}
	}
	return h, nil
}

// handleHomeSeen 记下「看过首页」的时刻：之后进入各组的集才算「新」。
func (s *Server) handleHomeSeen(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req struct {
		At string `json:"at"`
	}
	_ = readJSON(r, &req)
	at, err := time.Parse(time.RFC3339, req.At)
	if err != nil || at.After(time.Now().Add(time.Minute)) {
		at = time.Now()
	}
	if err := s.st.SetSetting(seenKey(u.ID), at.UTC().Format(time.RFC3339)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	go func() { _, _ = s.home(u.ID) }() // 每次打开首页都会走到这里，先算好下一次要用的
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTrackerRefresh(w http.ResponseWriter, r *http.Request) {
	queued := s.tracker.Refresh()
	writeJSON(w, http.StatusOK, map[string]any{"queued": queued, "tracker": s.tracker.State()})
}

func (s *Server) handlePending(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ws, err := s.st.PendingSourceWorks()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"works": s.decorate(u.ID, ws)})
}

// ---- B2 作品 ----

func (s *Server) handleListWorks(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	weekday, _ := strconv.Atoi(q.Get("weekday"))
	collection := q.Get("collection")
	if !store.ValidCollection(collection) {
		writeErr(w, http.StatusBadRequest, "未知的收藏状态")
		return
	}
	works, err := s.st.ListWorks(store.WorkFilter{
		Season:     q.Get("season"),
		Tag:        q.Get("tag"),
		Query:      strings.TrimSpace(q.Get("q")),
		Weekday:    weekday,
		Airing:     q.Get("airing") == "true",
		Collection: collection,
		Favorite:   q.Get("favorite") == "true",
		Mine:       q.Get("mine") == "true",
		UserID:     u.ID,
		Limit:      limit,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"works": s.decorate(u.ID, works)})
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func (s *Server) handleWorkDetail(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	work, err := s.st.GetWork(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}

	// 没有章节表时当场补（一次 bgm 请求）；放送中的过期章节表在后台补。
	episodes, _ := s.st.ListEpisodes(id)
	if len(episodes) == 0 {
		ctx, cancel := context.WithTimeout(store.Background(r.Context(), "补章节表"), 20*time.Second)
		if err := s.syncer.EnsureEpisodes(ctx, work); err != nil {
			logx.L("api").Warn("补章节表失败", "work", work.TitleCN, "err", err)
		}
		cancel()
		episodes, _ = s.st.ListEpisodes(id)
	} else {
		go func(wk store.Work) {
			ctx, cancel := context.WithTimeout(store.Background(context.Background(), "补章节表"), 30*time.Second)
			defer cancel()
			_ = s.syncer.EnsureEpisodes(ctx, &wk)
		}(*work)
	}
	refreshing := !work.Removed && s.maybeRefreshReleases(work)
	s.media.EnsureStills(work)

	decorated := s.decorate(u.ID, []store.Work{*work})
	d := decorated[0]

	releases, packs, err := s.st.ListReleasesForWork(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	files, _ := s.st.ListFilesByWork(id)
	progress, _ := s.st.ProgressForWork(u.ID, id)

	filesByEp := map[int64][]store.File{}
	for _, f := range files {
		if f.Role == "sub" {
			continue
		}
		filesByEp[f.EpisodeID] = append(filesByEp[f.EpisodeID], f)
	}
	progByEp := map[int64]store.Progress{}
	for _, p := range progress {
		progByEp[p.EpisodeID] = p
	}

	now := time.Now()
	eps := make([]episodeDTO, 0, len(episodes))
	for _, e := range episodes {
		e.Summary = meta.PlainText(e.Summary)
		dto := episodeDTO{
			Episode:  e,
			Releases: releases[e.ID],
			Files:    filesByEp[e.ID],
			Aired:    episodeAired(e, work, now),
		}
		if dto.Releases == nil {
			dto.Releases = []store.Release{}
		}
		if dto.Files == nil {
			dto.Files = []store.File{}
		}
		if p, ok := progByEp[e.ID]; ok {
			pp := p
			dto.Progress = &pp
		}
		dto.CoverURL = episodeCover(e, dto.Files, dto.Progress)
		eps = append(eps, dto)
	}

	var series []seriesDTO
	if work.SeriesID > 0 {
		if sr, err := s.st.GetSeries(work.SeriesID); err == nil {
			ws, _ := s.st.WorksInSeries(work.SeriesID)
			series = s.buildSeries([]store.Series{*sr}, s.decorate(u.ID, ws))
		}
	}
	if series == nil {
		series = []seriesDTO{}
	}
	rss, _ := s.st.ListWorkRSS(id)
	merged, _ := s.st.MergedInto(id)

	writeJSON(w, http.StatusOK, map[string]any{
		"work":       d,
		"merged":     merged,
		"episodes":   eps,
		"packs":      packs,
		"series":     series,
		"rss":        rss,
		"refreshing": refreshing,
	})
}

func episodeAired(e store.Episode, w *store.Work, now time.Time) bool {
	if e.AirAt != "" {
		if t, err := time.Parse(time.RFC3339, e.AirAt); err == nil {
			return !t.After(now)
		}
	}
	if e.AirDate != "" {
		return e.AirDate < now.In(catalog.JST()).Format("2006-01-02")
	}
	return w.Status != "RELEASING" && w.Status != "NOT_YET_RELEASED"
}

// maybeRefreshReleases 作品页打开时，发布列表超过 30 分钟没更新就在后台拉一次（蜜柑较慢，不阻塞页面）。
func (s *Server) maybeRefreshReleases(w *store.Work) bool {
	last, _ := time.Parse(time.RFC3339, w.ReleasesAt)
	if !last.IsZero() && time.Since(last) < 30*time.Minute {
		return false
	}
	s.ops.RefreshReleases(w.ID)
	return true
}

// ---- D26 收藏状态与最爱 ----

func (s *Server) handleSetCollection(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := readJSON(r, &req); err != nil || !store.ValidCollection(req.Status) {
		writeErr(w, http.StatusBadRequest, "收藏状态无效")
		return
	}
	work, err := s.st.GetWork(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	before, err := s.st.Collection(u.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note(r, "status", store.CollectionName(before.Status)+" → "+store.CollectionName(req.Status))
	if err := s.st.For(r.Context()).SetCollectionStatus(u.ID, id, req.Status); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.account.PushCollection(work, req.Status)
	if req.Status == store.ColDoing {
		// 标成在看：立刻去找下载源，首页「有更新 / 等字幕」才有数据。
		s.ops.RefreshReleases(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": req.Status})
}

func (s *Server) handleSetFavorite(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		Favorite bool `json:"favorite"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !req.Favorite {
		renameOp(r, "取消最爱")
	}
	if err := s.st.For(r.Context()).SetFavorite(u.ID, id, req.Favorite); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorite": req.Favorite})
}

// autoCollection 实现 D26 的自动变化：无状态的番播放时设「在看」；已完结且正片全看完时改「看过」。
// 返回自动改成的状态（没改返回空串）。
func (s *Server) autoCollection(r *http.Request, workID int64, played bool) string {
	userID := userFrom(r.Context()).ID
	st := s.st.For(store.Doing(r.Context(), "自动设置收藏状态"))
	set := func(from, to string) {
		logEvent(r, "自动设置收藏状态", "work", s.workName(workID), "status", store.CollectionName(from)+" → "+store.CollectionName(to))
	}
	c, err := s.st.Collection(userID, workID)
	if err != nil {
		return ""
	}
	work, err := s.st.GetWork(workID)
	if err != nil {
		return ""
	}
	changed := ""
	if played && c.Status == "" {
		if st.SetCollectionStatus(userID, workID, store.ColDoing) == nil {
			set("", store.ColDoing)
			s.account.PushCollection(work, store.ColDoing)
			c.Status = store.ColDoing
			changed = store.ColDoing
		}
	}
	if c.Status != store.ColDoing || work.Status != "FINISHED" {
		return changed
	}
	eps, _ := s.st.ListEpisodes(workID)
	prog, _ := s.st.ProgressForWork(userID, workID)
	finished := map[int64]bool{}
	for _, p := range prog {
		if p.Finished {
			finished[p.EpisodeID] = true
		}
	}
	mains := 0
	for _, e := range eps {
		if e.Type != store.EpMain {
			continue
		}
		mains++
		if !finished[e.ID] {
			return changed
		}
	}
	if mains == 0 || st.SetCollectionStatus(userID, workID, store.ColCollect) != nil {
		return changed
	}
	set(store.ColDoing, store.ColCollect)
	s.account.PushCollection(work, store.ColCollect)
	return store.ColCollect
}

// ---- 作品级设置：改名（B2）、自动下载与排除词（D27 / D5）----

func (s *Server) handleWorkPrefs(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req store.WorkPrefs
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	before, err := s.st.GetWork(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	if req.AutoDownload != nil && *req.AutoDownload {
		pref := before.SubgroupPref
		if req.SubgroupPref != nil {
			pref = *req.SubgroupPref
		}
		if strings.TrimSpace(pref) == "" {
			writeErr(w, http.StatusBadRequest, "先下载一集或选一个偏好字幕组，才能开自动下载")
			return
		}
	}
	if err := s.st.For(r.Context()).UpdateWorkPrefs(id, req); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	work, err := s.st.GetWork(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	note(r, "changed", prefsChanges(before, work))
	writeJSON(w, http.StatusOK, work)
}

// handleRemoveWork 把作品移出媒体库：记录都留着，重新加入就和以前一样。files=true 时视频也删掉。
func (s *Server) handleRemoveWork(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	if _, err := s.st.GetWork(id); err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	deleteFiles := r.URL.Query().Get("files") == "true"
	note(r, "deleteFiles", deleteFiles)
	trashed := []int64{} // 撤销时要从回收站拿回来的
	if deleteFiles {
		files, err := s.st.ListFilesByWork(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, f := range files {
			if !f.ReadOnly {
				trashed = append(trashed, f.ID)
			}
		}
	}
	if err := s.tasks.RemoveWork(r.Context(), id, deleteFiles); err != nil {
		s.writeLibraryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"trashed": trashed})
}

func (s *Server) handleRestoreWork(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	if _, err := s.st.GetWork(id); err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	if err := s.st.For(r.Context()).RestoreWork(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleUnmerge 把并错的番拆出来，重新作为单独一部加入；合并时搬过去的下载和进度不动。
func (s *Server) handleUnmerge(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	bgmID, err2 := strconv.ParseInt(r.PathValue("bgmId"), 10, 64)
	if err != nil || err2 != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	note(r, "bgmId", bgmID)
	if err := s.st.For(r.Context()).Unmerge(id, bgmID); err != nil {
		writeErr(w, http.StatusNotFound, "这部番没有并到这里")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	newID, err := s.syncer.ImportSubject(ctx, bgmID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "已经拆开，但没能重新加入："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workId": newID})
}

// ---- D25 下载源对应 ----

func (s *Server) handleWorkSources(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	work, err := s.st.GetWork(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	rss, _ := s.st.ListWorkRSS(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"mikanId":    work.MikanID,
		"state":      work.SourceState,
		"candidates": work.SourceCandidates,
		"error":      work.SourceError,
		"releasesAt": work.ReleasesAt,
		"rss":        rss,
	})
}

func (s *Server) handleSetMikan(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		MikanID int64 `json:"mikanId"`
	}
	if err := readJSON(r, &req); err != nil || req.MikanID < 0 {
		writeErr(w, http.StatusBadRequest, "蜜柑番剧 ID 无效")
		return
	}
	note(r, "mikanId", req.MikanID)
	if err := s.sources.ConfirmSource(r.Context(), id, req.MikanID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.MikanID > 0 {
		s.ops.RefreshReleases(id)
	}
	s.handleWorkSources(w, r)
}

func (s *Server) handleAddRSS(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		URL      string `json:"url"`
		IsBackup bool   `json:"isBackup"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	note(r, "url", req.URL, "backup", req.IsBackup)
	if !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
		writeErr(w, http.StatusBadRequest, "RSS 地址要以 http:// 或 https:// 开头")
		return
	}
	if _, err := s.st.AddWorkRSS(id, req.URL, req.IsBackup); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.ops.RefreshReleases(id)
	s.handleWorkSources(w, r)
}

func (s *Server) handleDeleteRSS(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	rid, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "rid 无效")
		return
	}
	feeds, _ := s.st.ListWorkRSS(id)
	for _, f := range feeds {
		if f.ID == rid {
			note(r, "url", f.URL)
		}
	}
	if err := s.st.DeleteWorkRSS(id, rid); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.handleWorkSources(w, r)
}

func (s *Server) handleRefreshWork(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	res, err := s.sources.Refresh(ctx, id)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMikanSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "缺少关键字")
		return
	}
	cands, err := s.sources.SearchMikan(r.Context(), q)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "搜索蜜柑失败："+err.Error())
		return
	}
	type hit struct {
		source.Candidate
		WorkID int64 `json:"workId"` // 已经在库里时是作品 ID
	}
	out := make([]hit, 0, len(cands))
	for _, c := range cands {
		h := hit{Candidate: c}
		if wk, err := s.st.WorkByMikan(c.MikanID); err == nil && !wk.Removed {
			h.WorkID = wk.ID
		}
		out = append(out, h)
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": out})
}

// handleMikanImport 把蜜柑上搜到的番加进媒体库：经蜜柑番剧页上的 bgm 链接导入 bgm 条目
// （海报、简介、章节），并直接对应到这个蜜柑番剧。
func (s *Server) handleMikanImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MikanID int64 `json:"mikanId"`
	}
	if err := readJSON(r, &req); err != nil || req.MikanID <= 0 {
		writeErr(w, http.StatusBadRequest, "蜜柑番剧 ID 无效")
		return
	}
	note(r, "mikanId", req.MikanID)
	if wk, err := s.st.WorkByMikan(req.MikanID); err == nil {
		if err := s.st.For(r.Context()).AddWork(wk.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		note(r, "work", s.workName(wk.ID), "result", "已经在库里")
		writeJSON(w, http.StatusOK, map[string]any{"workId": wk.ID})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	bgmID, err := s.sources.Mikan().BgmSubject(ctx, req.MikanID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	id, err := s.syncer.ImportSubject(ctx, bgmID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := s.sources.ConfirmSource(r.Context(), id, req.MikanID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note(r, "work", s.workName(id), "bgmId", bgmID)
	writeJSON(w, http.StatusOK, map[string]any{"workId": id})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---- B3 系列 ----

func (s *Server) handleListSeries(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	list, err := s.st.ListSeries()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	works, _ := s.st.ListWorks(store.WorkFilter{})
	writeJSON(w, http.StatusOK, map[string]any{"series": s.buildSeries(list, s.decorate(u.ID, works))})
}

func (s *Server) handleSeriesDetail(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	sr, err := s.st.GetSeries(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "系列不存在")
		return
	}
	ws, _ := s.st.WorksInSeries(id)
	out := s.buildSeries([]store.Series{*sr}, s.decorate(u.ID, ws))
	if len(out) == 0 {
		writeErr(w, http.StatusNotFound, "系列为空")
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}

// handleEditSeries 改名、调序、加入作品（B3 本地编辑）。编辑过的系列不再被自动聚类改动。
func (s *Server) handleEditSeries(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		Name    *string `json:"name"`
		WorkIDs []int64 `json:"workIds"` // 新的顺序；包含不在本系列的作品时视为加入
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if _, err := s.st.GetSeries(id); err != nil {
		writeErr(w, http.StatusNotFound, "系列不存在")
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "系列名不能为空")
			return
		}
		note(r, "name", name)
		if err := s.st.RenameSeries(id, name); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if len(req.WorkIDs) > 0 {
		note(r, "works", s.workNames(req.WorkIDs))
	}
	for i, wid := range req.WorkIDs {
		if err := s.st.For(r.Context()).AssignSeries(wid, id, i+1); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	_ = s.st.LockSeries(id)
	_ = s.st.DeleteEmptySeries()
	s.handleSeriesDetail(w, r)
}

func (s *Server) handleMergeSeries(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		From int64 `json:"from"`
	}
	if err := readJSON(r, &req); err != nil || req.From <= 0 || req.From == id {
		writeErr(w, http.StatusBadRequest, "要合并的系列无效")
		return
	}
	note(r, "from", s.seriesName(req.From))
	if err := s.st.For(r.Context()).MergeSeries(req.From, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.st.LockSeries(id)
	s.handleSeriesDetail(w, r)
}

func (s *Server) handleRemoveFromSeries(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	workID, err := strconv.ParseInt(r.PathValue("workId"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "作品 id 无效")
		return
	}
	note(r, "work", s.workName(workID))
	if err := s.st.For(r.Context()).AssignSeries(workID, 0, 0); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.st.LockSeries(id)
	_ = s.st.DeleteEmptySeries()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleCreateSeries 新建系列（拆分：把若干作品拿出来单独成系列）。
func (s *Server) handleCreateSeries(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string  `json:"name"`
		WorkIDs []int64 `json:"workIds"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Name) == "" || len(req.WorkIDs) == 0 {
		writeErr(w, http.StatusBadRequest, "需要系列名和至少一部作品")
		return
	}
	note(r, "series", strings.TrimSpace(req.Name), "works", s.workNames(req.WorkIDs))
	id, err := s.st.CreateSeries(strings.TrimSpace(req.Name))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i, wid := range req.WorkIDs {
		if err := s.st.For(r.Context()).AssignSeries(wid, id, i+1); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	_ = s.st.LockSeries(id)
	_ = s.st.DeleteEmptySeries()
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

// handleDownloadMissing 补下一部作品缺的集（§8.1 系列批量下发，逐部选字幕组）。
func (s *Server) handleDownloadMissing(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		Subgroup string `json:"subgroup"`
	}
	_ = readJSON(r, &req)
	note(r, "subgroup", firstNonEmpty(req.Subgroup, "不限"))
	res, err := s.tracker.DownloadMissing(r.Context(), u.ID, id, strings.TrimSpace(req.Subgroup))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	note(r, "result", fmt.Sprintf("下发 %d 集，%d 集没有发布", res.Created, res.NoRelease))
	writeJSON(w, http.StatusOK, res)
}

// handleMergeWork 把这部作品并到另一部（B2 关联合并），文件不动、目录不变。
func (s *Server) handleMergeWork(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		Into int64 `json:"into"`
	}
	if err := readJSON(r, &req); err != nil || req.Into <= 0 {
		writeErr(w, http.StatusBadRequest, "目标作品无效")
		return
	}
	note(r, "into", s.workName(req.Into))
	if err := s.st.For(r.Context()).MergeWorks(id, req.Into); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.st.DeleteEmptySeries()
	writeJSON(w, http.StatusOK, map[string]any{"workId": req.Into})
}
