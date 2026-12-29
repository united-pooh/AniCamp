package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/assistant"
	"github.com/united-pooh/anicamp/server/internal/llm"
	"github.com/united-pooh/anicamp/server/internal/ops"
)

// chatCookie 是对话编号。不设有效期，浏览器关掉就没了。
const chatCookie = "anicamp_chat"

// chatID 取这个浏览器的对话编号，没有就发一个新的。
func chatID(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(chatCookie); err == nil && len(c.Value) == 32 {
		return c.Value
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{
		Name: chatCookie, Value: id, Path: "/api/v1/assistant", HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	return id
}

// ---- 模型设置 ----

func (s *Server) assistantConfig() llm.Config {
	var c llm.Config
	_ = s.st.GetJSON("assistant", &c)
	return c
}

func (s *Server) writeAssistantConfig(w http.ResponseWriter) {
	c := s.assistantConfig()
	writeJSON(w, http.StatusOK, map[string]any{"kind": c.Kind, "baseUrl": c.BaseURL, "model": c.Model, "hasKey": c.APIKey != ""})
}

func (s *Server) handleGetAssistant(w http.ResponseWriter, _ *http.Request) {
	s.writeAssistantConfig(w)
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// readAssistantConfig 读页面填的模型设置。API Key 留空是沿用原来的，但只在还是同一个网站时：
// 不然改一下地址，就能把存着的 Key 发到别处去。
func (s *Server) readAssistantConfig(w http.ResponseWriter, r *http.Request) (llm.Config, bool) {
	var c llm.Config
	if err := readJSON(r, &c); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return c, false
	}
	c.BaseURL, c.Model, c.APIKey = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/"), strings.TrimSpace(c.Model), strings.TrimSpace(c.APIKey)
	if old := s.assistantConfig(); c.APIKey == "" && hostOf(c.BaseURL) == hostOf(old.BaseURL) {
		c.APIKey = old.APIKey
	}
	note(r, "kind", c.Kind, "url", c.BaseURL, "model", c.Model)
	return c, true
}

func (s *Server) handlePutAssistant(w http.ResponseWriter, r *http.Request) {
	c, ok := s.readAssistantConfig(w, r)
	if !ok {
		return
	}
	if c.BaseURL == "" && c.Model == "" { // 两项都清空就是不用助手了，Key 也一起删掉
		c = llm.Config{}
	} else if err := c.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.st.SetJSON("assistant", c); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeAssistantConfig(w)
}

func (s *Server) handleTestAssistant(w http.ResponseWriter, r *http.Request) {
	c, ok := s.readAssistantConfig(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := s.assistant.Test(ctx, c, actorOf(r)); err != nil {
		note(r, "result", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	note(r, "result", "正常")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 对话 ----

func actorOf(r *http.Request) ops.Actor {
	u := userFrom(r.Context())
	return ops.Actor{UserID: u.ID, Username: u.Username}
}

// handleAssistantStream 推送对话内容：连上先给全部，之后只给变了的。
func (s *Server) handleAssistantStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "当前连接不支持实时推送")
		return
	}
	watch := s.assistant.Watch(chatID(w, r), userFrom(r.Context()).ID)
	defer watch.Close()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	for {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		u, changed := watch.Next(ctx)
		cancel()
		if r.Context().Err() != nil {
			return
		}
		msg := []byte(": ping\n\n")
		if changed {
			raw, _ := json.Marshal(u)
			msg = fmt.Appendf(nil, "data: %s\n\n", raw)
		}
		if _, err := w.Write(msg); err != nil {
			return
		}
		fl.Flush()
		time.Sleep(40 * time.Millisecond) // 文字一个个来时攒一下再发
	}
}

func (s *Server) handleAssistantSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	note(r, "text", ops.Clip(strings.TrimSpace(req.Text)))
	assistantDone(w, s.assistant.Send(chatID(w, r), actorOf(r), req.Text))
}

func (s *Server) handleAssistantStop(w http.ResponseWriter, r *http.Request) {
	s.assistant.Stop(chatID(w, r), userFrom(r.Context()).ID)
	assistantDone(w, nil)
}

func (s *Server) handleAssistantNew(w http.ResponseWriter, r *http.Request) {
	s.assistant.Reset(chatID(w, r), userFrom(r.Context()).ID)
	assistantDone(w, nil)
}

func (s *Server) handleAssistantConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Item    int  `json:"item"`
		Version int  `json:"version"`
		Apply   bool `json:"apply"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	choice := "取消"
	if req.Apply {
		choice = "应用"
	}
	note(r, "choice", choice)
	assistantDone(w, s.assistant.Decide(chatID(w, r), userFrom(r.Context()).ID, req.Item, req.Version, req.Apply))
}

func assistantDone(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case errors.Is(err, assistant.ErrBusy), errors.Is(err, assistant.ErrNoPending):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}
