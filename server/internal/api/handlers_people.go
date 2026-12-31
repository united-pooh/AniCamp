package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/people"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// ---- B1 人物 ----

func (s *Server) handleSearchPeople(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "缺少搜索词")
		return
	}
	rows, err := s.people.Search(q, 60)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	st := s.people.State()
	writeJSON(w, http.StatusOK, map[string]any{
		"people": rows, "imported": st.ImportedAt != "", "importing": st.Running,
	})
}

type personDTO struct {
	*people.Person
	Refreshing bool `json:"refreshing"`
}

func (s *Server) handlePerson(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	p, refreshing, err := s.people.Person(ctx, id)
	if errors.Is(err, people.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	works, err := s.st.ListWorks(store.WorkFilter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	library := map[int64]store.Work{}
	for _, wk := range works {
		if wk.BgmSubjectID > 0 {
			library[wk.BgmSubjectID] = withCustomImages(wk)
		}
	}
	mark := func(items []people.WorkItem) {
		for i := range items {
			if wk, ok := library[items[i].BgmID]; ok {
				items[i].WorkID, items[i].Title, items[i].Cover = wk.ID, wk.TitleCN, wk.CoverURL
				items[i].Date, items[i].Score = wk.AirDate, wk.Rating
			}
		}
	}
	for _, c := range p.Characters {
		mark(c.Works)
	}
	mark(p.Works)
	p.Prefer(func(bgmID int64) bool { return library[bgmID].ID > 0 })
	writeJSON(w, http.StatusOK, personDTO{p, refreshing})
}

func (s *Server) handlePersonImage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	url, err := s.people.PersonImage(ctx, id)
	switch {
	case errors.Is(err, people.ErrNotFound), err == nil && url == "":
		writeErr(w, http.StatusNotFound, "没有头像")
		return
	case err != nil:
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	p, err := s.media.Image(ctx, url)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=604800")
	http.ServeFile(w, r, p)
}

func (s *Server) handlePeopleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.people.State())
}

func (s *Server) handlePeopleImport(w http.ResponseWriter, r *http.Request) {
	if err := s.people.StartImport(); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.people.State())
}

func (s *Server) handlePeopleCancel(w http.ResponseWriter, r *http.Request) {
	s.people.CancelImport()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 库外作品：搜 bgm、看简介，再决定加不加 ----

type subjectDTO struct {
	BgmID     int64   `json:"bgmId"`
	WorkID    int64   `json:"workId"` // 已经在库里时才有
	Title     string  `json:"title"`
	TitleOrig string  `json:"titleOrig"`
	Cover     string  `json:"cover"`
	Date      string  `json:"date"`
	Score     float64 `json:"score"`
	Format    string  `json:"format"`
	Episodes  int     `json:"episodes"`
	Summary   string  `json:"summary"`
}

func (s *Server) subjectOf(sub *meta.Subject) subjectDTO {
	out := subjectDTO{
		BgmID: sub.ID, Title: catalog.PickTitle(sub.NameCN, "", sub.Name), TitleOrig: sub.Name,
		Cover: firstNonEmpty(sub.Images.Large, sub.Images.Common, sub.Images.Medium),
		Date:  sub.Date, Score: sub.Rating.Score, Format: sub.Platform, Episodes: sub.MainEpisodes(),
		Summary: meta.PlainText(sub.Summary),
	}
	if wk, err := s.st.WorkByBgm(sub.ID); err == nil && !wk.Removed {
		out.WorkID = wk.ID
	}
	return out
}

func (s *Server) handleSearchSubjects(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "缺少搜索词")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	subs, err := s.bgm.Search(ctx, q, 20)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "搜索 bgm 失败："+err.Error())
		return
	}
	out := make([]subjectDTO, len(subs))
	for i := range subs {
		out[i] = s.subjectOf(&subs[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"subjects": out})
}

func (s *Server) handleSubject(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sub, err := s.bgm.Subject(ctx, id)
	if err != nil {
		var he *bgm.HTTPError
		if errors.As(err, &he) && he.Status == http.StatusNotFound {
			writeErr(w, http.StatusNotFound, "bgm 上没有这部作品")
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.subjectOf(sub))
}

func (s *Server) handleSubjectImport(w http.ResponseWriter, r *http.Request) {
	bgmID, err := pathID(r)
	if err != nil || bgmID <= 0 {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	note(r, "bgmId", bgmID)
	if wk, err := s.st.WorkByBgm(bgmID); err == nil {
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
	id, err := s.syncer.ImportSubject(ctx, bgmID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	note(r, "work", s.workName(id))
	writeJSON(w, http.StatusOK, map[string]any{"workId": id})
}
