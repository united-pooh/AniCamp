package api

import (
	"net/http"
	"strconv"

	"github.com/united-pooh/anicamp/server/internal/history"
	"github.com/united-pooh/anicamp/server/internal/store"
)

const historyPage = 60

// handleWorkHistory 是这部番的改动记录：?episode= 只看某一集，?before= 接着看更早的。
func (s *Server) handleWorkHistory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	episode, _ := strconv.ParseInt(r.URL.Query().Get("episode"), 10, 64)
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	page, err := history.List(s.st, store.EventFilter{
		Viewer: userFrom(r.Context()).ID, WorkID: id, EpisodeID: episode, Before: before, Limit: historyPage,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}
