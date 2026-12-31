package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/united-pooh/anicamp/server/internal/library"
)

// ---- 回收站 ----

func (s *Server) handleListTrash(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListTrash()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": list, "keepDays": library.TrashDays})
}

func (s *Server) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := readJSON(r, &req); err != nil || len(req.IDs) == 0 {
		writeErr(w, http.StatusBadRequest, "没有选文件")
		return
	}
	n, err := library.Restore(s.st.For(r.Context()), req.IDs)
	note(r, "restored", n)
	if err != nil {
		note(r, "err", err.Error())
	}
	if err != nil && (n == 0 || errors.Is(err, library.ErrOffline)) {
		s.writeLibraryErr(w, err)
		return
	}
	out := map[string]any{"restored": n, "error": ""}
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	n, freed, err := library.EmptyTrash(s.st.For(r.Context()), time.Now())
	note(r, "files", n, "freed", freed)
	if err != nil {
		s.writeLibraryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": n, "freed": freed})
}
