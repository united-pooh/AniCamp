package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func (e *env) mcp(t *testing.T, token string) int {
	t.Helper()
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := e.client.Do(r) // 带着网页的登录 Cookie
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestMCPTokensEndpoints(t *testing.T) {
	e := newEnv(t)
	resp, raw := e.do(t, "POST", "/api/v1/mcp/tokens", strings.NewReader(`{"name":"paw","canWrite":true}`), "application/json")
	var made struct {
		Token string         `json:"token"`
		Info  store.MCPToken `json:"info"`
	}
	if err := json.Unmarshal(raw, &made); err != nil || resp.StatusCode != 200 || made.Token == "" || !made.Info.CanWrite {
		t.Fatalf("新建 = %d %s", resp.StatusCode, raw)
	}
	if entry := e.ops()[len(e.ops())-1]; entry.Msg != "新建访问令牌" || attr(entry, "name") != "paw" || attr(entry, "access") != "可修改" {
		t.Errorf("日志 = %+v", entry)
	}
	if code := e.mcp(t, made.Token); code != 200 {
		t.Errorf("用新令牌连接 = %d", code)
	}
	if code := e.mcp(t, ""); code != 401 {
		t.Errorf("只带网页 Cookie = %d，应为 401", code)
	}
	if _, raw = e.do(t, "GET", "/api/v1/mcp/tokens", nil, ""); strings.Contains(string(raw), made.Token) || !strings.Contains(string(raw), made.Info.Tail) {
		t.Errorf("列表只该有末 4 位：%s", raw)
	}
	e.send(t, "POST", "/api/v1/mcp/tokens", `{"name":"  "}`, 400)
	e.send(t, "POST", "/api/v1/mcp/tokens", `{"name":"paw"}`, 400) // 日志里靠名字认是谁，不能重名

	path := fmt.Sprintf("/api/v1/mcp/tokens/%d", made.Info.ID)
	if entry := e.send(t, "DELETE", path, "", 200); entry.Msg != "停用访问令牌" || attr(entry, "name") != "paw" {
		t.Errorf("日志 = %+v", entry)
	}
	if code := e.mcp(t, made.Token); code != 401 {
		t.Errorf("停用后连接 = %d，应为 401", code)
	}
	e.send(t, "DELETE", path, "", 404)
	for _, l := range e.ops() {
		if strings.Contains(fmt.Sprint(l), made.Token) {
			t.Errorf("日志里出现了令牌：%+v", l)
		}
	}
}

func TestChangesEndpoints(t *testing.T) {
	e := newEnv(t)
	wid, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "某番"})
	eid, _ := e.st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1})
	svc := ops.New(ops.Deps{Store: e.st})
	title, summary := "出发", "新简介"
	res, err := svc.UpdateMetadata(ops.Op{Actor: ops.Actor{Username: "u", Source: "paw"}, Tool: "update_metadata", Reason: "补标题"},
		[]ops.Edit{{Kind: store.KindEpisode, ID: eid, Title: &title, Summary: &summary}})
	if err != nil {
		t.Fatal(err)
	}

	resp, raw := e.do(t, "GET", "/api/v1/mcp/calls", nil, "")
	var list struct {
		Calls []store.Call `json:"calls"`
		More  bool         `json:"more"`
	}
	if err := json.Unmarshal(raw, &list); err != nil || resp.StatusCode != 200 || len(list.Calls) != 1 || len(list.Calls[0].Changes) != 2 || list.Calls[0].Source != "paw" {
		t.Fatalf("列表 = %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "restore") || strings.Contains(string(raw), "args") {
		t.Errorf("不该返回撤销用的原始值和参数：%s", raw)
	}

	one := fmt.Sprintf("/api/v1/mcp/changes/%d/undo", res.Changes[0].ID)
	entry := e.send(t, "POST", one, "", 200)
	if entry.Msg != "撤销修改" || attr(entry, "object") != "某番 · 第 1 集" || attr(entry, "changed") != "标题 出发 → 空" || attr(entry, "user") != "u" {
		t.Errorf("日志 = %+v", entry)
	}
	if ep, _ := e.st.GetEpisode(eid); ep.Title != "" || ep.Summary != "新简介" {
		t.Errorf("只该撤销标题：%+v", ep)
	}
	e.send(t, "POST", one, "", 409)
	e.send(t, "POST", fmt.Sprintf("/api/v1/mcp/calls/%d/undo", res.CallID), "", 200)
	if ep, _ := e.st.GetEpisode(eid); ep.Summary != "" {
		t.Errorf("整次撤销后 = %+v", ep)
	}
	if calls, _, _ := e.st.ListCalls(0, 10); len(calls) != 4 || calls[0].Source != "网页" {
		t.Errorf("撤销也要留记录（含失败的那次）：%+v", calls)
	}
}

func TestMCPEndpointsNeedAdmin(t *testing.T) {
	e := newEnv(t)
	if _, err := e.st.DB().Exec(`UPDATE users SET is_admin = 0`); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"GET", "/api/v1/mcp/tokens"}, {"POST", "/api/v1/mcp/tokens"}, {"DELETE", "/api/v1/mcp/tokens/1"},
		{"GET", "/api/v1/mcp/calls"}, {"POST", "/api/v1/mcp/calls/1/undo"}, {"POST", "/api/v1/mcp/changes/1/undo"},
	} {
		if resp, _ := e.do(t, c[0], c[1], strings.NewReader(`{"name":"x"}`), "application/json"); resp.StatusCode != 403 {
			t.Errorf("%s %s = %d，应为 403", c[0], c[1], resp.StatusCode)
		}
	}
}
