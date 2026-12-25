package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
)

type staffItem struct {
	Name     string `json:"name"`
	Relation string `json:"relation"`
}

type castItem struct {
	Character string   `json:"character"`
	Relation  string   `json:"relation"`
	Actors    []string `json:"actors"`
	Image     string   `json:"image"`
}

type credits struct {
	Staff []staffItem `json:"staff"`
	Cast  []castItem  `json:"cast"`
	at    time.Time
}

var (
	creditsMu    sync.Mutex
	creditsCache = map[int64]*credits{}
)

// 作品页详情区只列关键职位（§7.1），按这个顺序排。
var staffOrder = []string{"原作", "导演", "总导演", "系列构成", "脚本", "人物设定", "角色设计", "总作画监督", "美术监督", "音乐", "音响监督", "动画制作", "制作"}

func staffRank(rel string) int {
	for i, r := range staffOrder {
		if rel == r {
			return i
		}
	}
	return -1
}

// handleCredits 作品的制作人员与角色声优（bgm 人物 / 角色接口，内存缓存 12 小时）。
func (s *Server) handleCredits(w http.ResponseWriter, r *http.Request) {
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
	if work.BgmSubjectID == 0 {
		writeJSON(w, http.StatusOK, credits{Staff: []staffItem{}, Cast: []castItem{}})
		return
	}
	creditsMu.Lock()
	if c, ok := creditsCache[work.BgmSubjectID]; ok && time.Since(c.at) < 12*time.Hour {
		creditsMu.Unlock()
		writeJSON(w, http.StatusOK, c)
		return
	}
	creditsMu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var persons []bgm.Person
	var chars []bgm.Character
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { persons, err = s.bgm.Persons(ctx, work.BgmSubjectID); return })
	g.Go(func() (err error) { chars, err = s.bgm.Characters(ctx, work.BgmSubjectID); return })
	if err := g.Wait(); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}

	out := &credits{Staff: []staffItem{}, Cast: []castItem{}, at: time.Now()}
	seen := map[string]bool{}
	for _, p := range persons {
		if staffRank(p.Relation) < 0 || seen[p.Relation+p.Name] {
			continue
		}
		seen[p.Relation+p.Name] = true
		out.Staff = append(out.Staff, staffItem{Name: p.Name, Relation: p.Relation})
	}
	sort.SliceStable(out.Staff, func(i, j int) bool { return staffRank(out.Staff[i].Relation) < staffRank(out.Staff[j].Relation) })
	for _, c := range chars {
		item := castItem{Character: c.Name, Relation: c.Relation, Actors: []string{}, Image: firstNonEmpty(c.Images.Grid, c.Images.Small, c.Images.Medium)}
		for _, a := range c.Actors {
			item.Actors = append(item.Actors, a.Name)
		}
		out.Cast = append(out.Cast, item)
	}
	sort.SliceStable(out.Cast, func(i, j int) bool {
		return strings.Contains(out.Cast[i].Relation, "主角") && !strings.Contains(out.Cast[j].Relation, "主角")
	})
	if len(out.Cast) > 16 {
		out.Cast = out.Cast[:16]
	}

	creditsMu.Lock()
	creditsCache[work.BgmSubjectID] = out
	creditsMu.Unlock()
	writeJSON(w, http.StatusOK, out)
}
