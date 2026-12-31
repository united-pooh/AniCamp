package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// admin 用在只给管理员的接口上，放在 auth 里面。
func admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := userFrom(r.Context()); u == nil || !u.IsAdmin {
			writeErr(w, http.StatusForbidden, "只有管理员能用")
			return
		}
		h(w, r)
	}
}

// ---- 访问令牌 ----

func (s *Server) handleListMCPTokens(w http.ResponseWriter, _ *http.Request) {
	list, err := s.st.ListMCPTokens()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
}

// handleNewMCPToken 新建访问令牌。原文只在这里返回一次，库里只有哈希。
func (s *Server) handleNewMCPToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		CanWrite bool   `json:"canWrite"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	name, access := strings.TrimSpace(req.Name), "只读"
	if req.CanWrite {
		access = "可修改"
	}
	note(r, "name", name, "access", access)
	if n := utf8.RuneCountInString(name); n == 0 || n > 40 {
		writeErr(w, http.StatusBadRequest, "名字要填，最多 40 字")
		return
	}
	list, err := s.st.ListMCPTokens()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, t := range list { // 日志和修改记录靠名字认是谁改的
		if t.Name == name {
			writeErr(w, http.StatusBadRequest, "已经有叫这个名字的令牌")
			return
		}
	}
	plain, t, err := s.st.CreateMCPToken(userFrom(r.Context()).ID, name, req.CanWrite)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": plain, "info": t})
}

func (s *Server) handleDeleteMCPToken(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	list, _ := s.st.ListMCPTokens()
	for _, t := range list {
		if t.ID == id {
			note(r, "name", t.Name)
		}
	}
	if err := s.st.DeleteMCPToken(id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "这个令牌已经停用了")
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 修改记录 ----

func (s *Server) handleListMCPCalls(w http.ResponseWriter, r *http.Request) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	calls, more, err := s.st.ListCalls(before, 30)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"calls": calls, "more": more})
}

// undoHandler 撤销一项（Undo）或一整次（UndoCall）。
func (s *Server) undoHandler(undo func(op ops.Op, id int64) (*ops.Result, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "id 无效")
			return
		}
		u := userFrom(r.Context())
		res, err := undo(ops.Op{Actor: ops.Actor{UserID: u.ID, Username: u.Username, Source: ops.FromWeb}, Tool: "undo_changes", Title: "撤销修改"}, id)
		if err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		objects, texts := []string{}, []string{}
		for _, c := range res.Changes {
			if len(objects) == 0 || objects[len(objects)-1] != c.Object {
				objects = append(objects, c.Object)
			}
			texts = append(texts, ops.ChangeText(c))
		}
		note(r, "object", ops.Clip(strings.Join(objects, "、")), "changed", ops.Clip(strings.Join(texts, "；")), "record", "#"+strconv.FormatInt(res.CallID, 10))
		if len(res.Conflicts) > 0 {
			note(r, "conflicts", strings.Join(res.Conflicts, "；"))
		}
		writeJSON(w, http.StatusOK, map[string]any{"undone": len(res.Changes), "conflicts": res.Conflicts})
	}
}
