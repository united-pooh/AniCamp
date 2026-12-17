package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

type workDTO struct {
	store.Work
	Stat store.WorkStat `json:"stat"`
}

type episodeDTO struct {
	store.Episode
	Releases []store.Release `json:"releases"`
	Files    []store.File    `json:"files"`
	Progress *store.Progress `json:"progress"`
	Aired    bool            `json:"aired"`
}

type seriesDTO struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Works    []workDTO `json:"works"`
	Progress seriesProgress `json:"progress"`
}

type seriesProgress struct {
	WatchedEpisodes int     `json:"watchedEpisodes"`
	TotalEpisodes   int     `json:"totalEpisodes"`
	DownloadedEpisodes int  `json:"downloadedEpisodes"`
	LastWorkID      int64   `json:"lastWorkId"`
	LastEpisodeID   int64   `json:"lastEpisodeId"`
	LastPositionSec float64 `json:"lastPositionSec"`
	LastDurationSec float64 `json:"lastDurationSec"`
	LastUpdatedAt   string  `json:"lastUpdatedAt"`
}

func jst() *time.Location {
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		return time.UTC
	}
	return loc
}

func todayWeekday() int {
	wd := int(time.Now().In(jst()).Weekday())
	if wd == 0 {
		wd = 7
	}
	return wd
}

func todayDate() string { return time.Now().In(jst()).Format("2006-01-02") }

func (s *Server) decorate(userID int64, works []store.Work) []workDTO {
	ids := make([]int64, 0, len(works))
	for _, w := range works {
		ids = append(ids, w.ID)
	}
	stats, _ := s.st.WorkStats(userID, ids)
	followed, _ := s.st.FollowedWorkIDs(userID)
	out := make([]workDTO, 0, len(works))
	for _, w := range works {
		w.Followed = followed[w.ID]
		d := workDTO{Work: w, Stat: stats[w.ID]}
		d.Stat.WorkID = w.ID
		out = append(out, d)
	}
	return out
}

func (s *Server) buildSeries(userID int64, series []store.Series, all []workDTO) []seriesDTO {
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
		out = append(out, seriesDTO{ID: sr.ID, Name: sr.Name, Works: ws, Progress: summarizeSeries(ws)})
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

// ---- F1 首页 ----

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	works, err := s.st.ListWorks(store.WorkFilter{Limit: 60})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	dtos := s.decorate(u.ID, works)

	wd := todayWeekday()
	today := []workDTO{}
	following := []workDTO{}
	for _, d := range dtos {
		// 只有「放送中」的作品才算今日放送；已完结的老番即便星期对得上也不算。
		if d.Weekday == wd && strings.EqualFold(d.Status, "RELEASING") {
			today = append(today, d)
		}
		if d.Followed {
			following = append(following, d)
		}
	}

	var hero *workDTO
	if len(today) > 0 {
		h := today[0]
		hero = &h
	} else if len(dtos) > 0 {
		h := dtos[0]
		hero = &h
	}

	cont, _ := s.st.ContinueWatching(u.ID, 12)
	if cont == nil {
		cont = []store.ContinueItem{}
	}
	seriesList, _ := s.st.ListSeries()

	// B5 放送日历：按星期分组的放送中作品。
	week := make([]map[string]any, 0, 7)
	for d := 1; d <= 7; d++ {
		ws := []workDTO{}
		for _, w := range dtos {
			if w.Weekday == d && strings.EqualFold(w.Status, "RELEASING") {
				ws = append(ws, w)
			}
		}
		week = append(week, map[string]any{"weekday": d, "works": ws})
	}

	season := dtos
	if len(season) > 24 {
		season = season[:24]
	}
	if season == nil {
		season = []workDTO{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"todayWeekday": wd,
		"todayDate":    todayDate(),
		"hero":         hero,
		"today":        today,
		"week":         week,
		"continue":     cont,
		"season":       season,
		"following":    following,
		"series":       s.buildSeries(u.ID, seriesList, dtos),
	})
}

// ---- B2 作品 ----

func (s *Server) handleListWorks(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	weekday, _ := strconv.Atoi(q.Get("weekday"))
	works, err := s.st.ListWorks(store.WorkFilter{
		Season:   q.Get("season"),
		Tag:      q.Get("tag"),
		Query:    q.Get("q"),
		Weekday:  weekday,
		Followed: q.Get("followed") == "true",
		UserID:   u.ID,
		Limit:    limit,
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
	decorated := s.decorate(u.ID, []store.Work{*work})
	d := decorated[0]

	episodes, _ := s.st.ListEpisodes(id)
	releases, _ := s.st.ListReleasesForWork(id)
	files, _ := s.st.ListFilesByWork(id)
	progress, _ := s.st.ProgressForWork(u.ID, id)

	filesByEp := map[int64][]store.File{}
	for _, f := range files {
		filesByEp[f.EpisodeID] = append(filesByEp[f.EpisodeID], f)
	}
	progByEp := map[int64]store.Progress{}
	for _, p := range progress {
		progByEp[p.EpisodeID] = p
	}

	today := todayDate()
	eps := make([]episodeDTO, 0, len(episodes))
	for _, e := range episodes {
		dto := episodeDTO{
			Episode:  e,
			Releases: releases[e.ID],
			Files:    filesByEp[e.ID],
			Aired:    e.AirDate == "" || e.AirDate <= today,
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
		eps = append(eps, dto)
	}

	var series []seriesDTO
	if work.SeriesID > 0 {
		if sr, err := s.st.GetSeries(work.SeriesID); err == nil {
			ws, _ := s.st.WorksInSeries(work.SeriesID)
			series = s.buildSeries(u.ID, []store.Series{*sr}, s.decorate(u.ID, ws))
		}
	}
	if series == nil {
		series = []seriesDTO{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"work":     d,
		"episodes": eps,
		"series":   series,
	})
}

func (s *Server) handleFollow(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		Follow bool `json:"follow"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := s.st.SetFollow(u.ID, id, req.Follow); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"followed": req.Follow})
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
	writeJSON(w, http.StatusOK, map[string]any{"series": s.buildSeries(u.ID, list, s.decorate(u.ID, works))})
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
	out := s.buildSeries(u.ID, []store.Series{*sr}, s.decorate(u.ID, ws))
	if len(out) == 0 {
		writeErr(w, http.StatusNotFound, "系列为空")
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}
