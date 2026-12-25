package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
)

func logQuery(r *http.Request) logx.Query {
	q := logx.Query{Text: r.URL.Query().Get("q"), Mod: r.URL.Query().Get("mod")}
	if lv := r.URL.Query().Get("level"); lv != "" {
		q.MinLevel = logx.ParseLevel(lv)
	}
	q.Since, _ = strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	q.Limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	return q
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	q := logQuery(r)
	if q.Limit <= 0 || q.Limit > 2000 {
		q.Limit = 500
	}
	entries := s.logs.Entries(q)
	var last int64
	if all := s.logs.Entries(logx.Query{Limit: 1}); len(all) > 0 {
		last = all[0].Seq
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "lastSeq": last})
}

// handleLogStream 用 SSE 把新日志实时推给网页；先补发 since 之后缓冲里已有的。
func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "当前连接不支持实时推送")
		return
	}
	q := logQuery(r)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	ch, cancel := s.logs.Subscribe() // 先订阅再读缓冲，中间不会漏
	defer cancel()
	sent := q.Since
	send := func(e logx.Entry) bool {
		if e.Seq <= sent || !e.Matches(logx.Query{MinLevel: q.MinLevel, Mod: q.Mod, Text: q.Text}) {
			return true
		}
		sent = e.Seq
		b, _ := json.Marshal(e)
		_, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, b)
		return err == nil
	}
	fmt.Fprint(w, ": ok\n\n")
	for _, e := range s.logs.Entries(logx.Query{Since: q.Since}) {
		if !send(e) {
			return
		}
	}
	fl.Flush()

	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			if !send(e) {
				return
			}
			fl.Flush()
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

func (s *Server) handleLogExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="anicamp-%s.log"`, time.Now().Format("20060102-150405")))
	if err := s.logs.Export(w); err != nil {
		// 已经开始写了就没法改状态码，只能记一笔
		logx.L("api").Warn("导出日志失败", "err", err)
	}
}
