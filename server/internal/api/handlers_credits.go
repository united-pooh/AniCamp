package api

import (
	"context"
	"net/http"
	"time"

	"github.com/united-pooh/anicamp/server/internal/people"
)

type creditsDTO struct {
	people.Credits
	Refreshing bool `json:"refreshing"`
}

// handleCredits 作品的制作人员与角色声优（§7.1）：本地有就直接给，后台再更新。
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
		writeJSON(w, http.StatusOK, creditsDTO{Credits: people.Credits{Staff: []people.StaffItem{}, Cast: []people.CastItem{}}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	c, refreshing, err := s.people.Credits(ctx, people.FromWork(*work))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, creditsDTO{*c, refreshing})
}
