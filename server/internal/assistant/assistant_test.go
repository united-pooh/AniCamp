package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/llm"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/mcpserver"
	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// env 用真的 MCP 服务器和库，只有模型是假的：replies 里每一项回答一次。
type env struct {
	*Service
	st      *store.Store
	logs    *logx.Store
	actor   ops.Actor
	eps     []int64
	mu      sync.Mutex
	reqs    []llm.Request
	replies []reply
}

type reply func(ctx context.Context, onText func(string)) (llm.Message, error)

func newEnv(t *testing.T, replies ...reply) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	logs, err := logx.New(logx.Options{Dir: filepath.Join(dir, "logs"), Console: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	old := slog.Default()
	slog.SetDefault(slog.New(logs.Handler()))
	t.Cleanup(func() { slog.SetDefault(old); logs.Close() })
	u, err := st.CreateUser("pooh", "login-password", true)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{st: st, logs: logs, actor: ops.Actor{UserID: u.ID, Username: "pooh"}, replies: replies}
	wid, err := st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "某番", TitleOrig: "Original"})
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 3; n++ {
		id, err := st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: int64(9000 + n), Type: store.EpMain, Sort: float64(n), EpNo: float64(n), TitleOrig: "原題"})
		if err != nil {
			t.Fatal(err)
		}
		e.eps = append(e.eps, id)
	}
	srv := mcpserver.New(mcpserver.Deps{Store: st, Ops: ops.New(ops.Deps{Store: st})})
	e.Service = New(Deps{Connect: srv.Connect, Config: func() llm.Config { return llm.Config{Model: "m1"} }, Stream: e.stream})
	return e
}

func (e *env) stream(ctx context.Context, _ llm.Config, req llm.Request, onText func(string)) (llm.Message, error) {
	e.mu.Lock()
	e.reqs = append(e.reqs, req)
	n := len(e.reqs) - 1
	e.mu.Unlock()
	if n >= len(e.replies) {
		return llm.Message{}, fmt.Errorf("多问了一次模型")
	}
	m, err := e.replies[n](ctx, onText)
	m.Role = llm.Assistant
	return m, err
}

func say(s string) reply {
	return func(_ context.Context, onText func(string)) (llm.Message, error) {
		for _, r := range s {
			onText(string(r))
		}
		return llm.Message{Text: s}, nil
	}
}

func use(calls ...llm.ToolCall) reply {
	return func(context.Context, func(string)) (llm.Message, error) { return llm.Message{Calls: calls}, nil }
}

func hang(s string) reply {
	return func(ctx context.Context, onText func(string)) (llm.Message, error) {
		onText(s)
		<-ctx.Done()
		return llm.Message{Text: s}, ctx.Err()
	}
}

func tool(name string, args any) llm.ToolCall {
	raw, _ := json.Marshal(args)
	return llm.ToolCall{ID: "c-" + name, Name: name, Input: raw}
}

// titles 改前几集的标题。
func (e *env) titles(vals ...string) llm.ToolCall {
	items := []any{}
	for i, v := range vals {
		items = append(items, map[string]any{"kind": "episode", "id": e.eps[i], "title": v})
	}
	return tool("update_metadata", map[string]any{"reason": "补标题", "items": items})
}

func (e *env) send(t *testing.T, text string) {
	t.Helper()
	if err := e.Send("c1", e.actor, text, nil); err != nil {
		t.Fatal(err)
	}
}

// wait 等到对话变成这个状态，返回当时的全部内容。
func (e *env) wait(t *testing.T, state string) []UpdateItem {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	w := e.Watch("c1", e.actor.UserID)
	defer w.Close()
	items := []UpdateItem{}
	for {
		u, ok := w.Next(ctx)
		if !ok {
			t.Fatalf("没等到 %s，现在是 %+v", state, items)
		}
		if u.Full {
			items = items[:0]
		}
		for _, it := range u.Items {
			if it.Index == len(items) {
				items = append(items, it)
			} else {
				items[it.Index] = it
			}
		}
		if u.State == state {
			return items
		}
	}
}

// answering 等到模型开始说话。
func (e *env) answering(t *testing.T) {
	t.Helper()
	for len(e.wait(t, Running)) < 2 {
		time.Sleep(time.Millisecond)
	}
}

func (e *env) title(t *testing.T, i int) string {
	t.Helper()
	ep, err := e.st.GetEpisode(e.eps[i])
	if err != nil {
		t.Fatal(err)
	}
	return ep.Title
}

func show(items []UpdateItem) string {
	var parts []string
	for _, it := range items {
		s := it.Kind + ":" + it.State + ":" + it.Text
		for _, c := range it.Changes {
			s += fmt.Sprintf("[%s %s %s>%s]", c.Object, c.Field, c.Before, c.After)
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n")
}

func same(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s：\n%s\n应为：\n%s", name, got, want)
	}
}

func TestAnswerWithTools(t *testing.T) {
	e := newEnv(t, use(tool("list_gaps", map[string]any{"kind": "episode_title"}), llm.ToolCall{ID: "bad", Name: "get_work", Input: json.RawMessage("{}"), Bad: true}), say("缺 3 集"), say("不客气"))
	e.send(t, "  缺什么？ ")
	same(t, "对话", show(e.wait(t, Idle)), "user::缺什么？\ntool:done:列出缺什么\ntext::缺 3 集")
	res := e.reqs[1].Messages[2].Results
	if !strings.Contains(res[0].Text, "原題") || res[0].IsError || !res[1].IsError {
		t.Errorf("工具结果 = %+v", res)
	}
	e.send(t, "谢谢")
	e.wait(t, Idle)
	if n := len(e.reqs[2].Messages); n != 5 {
		t.Errorf("第二句要带上前面的对话，实际 %d 条", n)
	}
	for _, r := range e.reqs {
		if r.System != e.reqs[0].System || len(r.Tools) != len(e.reqs[0].Tools) {
			t.Error("一段对话里系统提示和工具不能变")
		}
		for _, tool := range r.Tools {
			if strings.Contains(string(tool.Schema), "preview") {
				t.Errorf("%s 还让模型自己选要不要预览", tool.Name)
			}
		}
	}
}

func TestOneChangeAppliesDirectly(t *testing.T) {
	e := newEnv(t)
	e.replies = []reply{use(e.titles("出发")), say("改好了")}
	e.send(t, "把第 1 集标题改成出发")
	same(t, "对话", show(e.wait(t, Idle)), "user::把第 1 集标题改成出发\nchanges:applied:[某番 · 第 1 集 标题 >出发]\ntext::改好了")
	same(t, "标题", e.title(t, 0), "出发")
	calls, _, _ := e.st.ListCalls(0, 10)
	if len(calls) != 1 || calls[0].Source != "助手" || calls[0].Model != "m1" || calls[0].Prompt != "把第 1 集标题改成出发" {
		t.Errorf("记录 = %+v", calls)
	}
}

func TestManyChangesNeedApproval(t *testing.T) {
	e := newEnv(t)
	e.replies = []reply{use(e.titles("甲", "乙")), say("改好了")}
	e.send(t, "补标题")
	items := e.wait(t, Waiting)
	list := "[某番 · 第 1 集 标题 >甲][某番 · 第 2 集 标题 >乙]"
	same(t, "等确认", show(items[1:]), "changes:waiting:"+list)
	same(t, "没点应用之前", e.title(t, 0), "")
	if calls, _, _ := e.st.ListCalls(0, 10); len(calls) != 0 {
		t.Errorf("没点应用就有记录：%+v", calls)
	}
	if err := e.Decide("c1", e.actor.UserID, 1, items[1].Version+1, true); !errors.Is(err, ErrNoPending) {
		t.Errorf("清单对不上时 err = %v", err)
	}
	if err := e.Decide("c1", e.actor.UserID+1, 1, items[1].Version, true); !errors.Is(err, ErrNoPending) {
		t.Errorf("别的用户 err = %v", err)
	}
}

func TestApplyAndCancel(t *testing.T) {
	e := newEnv(t)
	e.replies = []reply{use(e.titles("甲", "乙")), use(e.titles("甲", "乙", "丙")), say("都改好了"), use(e.titles("子", "丑"))}
	e.send(t, "补标题")
	if err := e.Decide("c1", e.actor.UserID, 1, e.wait(t, Waiting)[1].Version, true); err != nil {
		t.Fatal(err)
	}
	// 接着又改一项：同一条消息里已经改过了，还要再确认
	items := e.wait(t, Waiting)
	same(t, "对话", show(items[1:]), "changes:applied:[某番 · 第 1 集 标题 >甲][某番 · 第 2 集 标题 >乙]\nchanges:waiting:[某番 · 第 3 集 标题 >丙]")
	same(t, "标题", e.title(t, 0)+e.title(t, 1)+e.title(t, 2), "甲乙")
	if err := e.Decide("c1", e.actor.UserID, 2, items[2].Version, true); err != nil {
		t.Fatal(err)
	}
	e.wait(t, Idle)
	same(t, "标题", e.title(t, 2), "丙")

	e.send(t, "再改")
	items = e.wait(t, Waiting)
	if err := e.Decide("c1", e.actor.UserID, len(items)-1, items[len(items)-1].Version, false); err != nil {
		t.Fatal(err)
	}
	items = e.wait(t, Idle)
	if last := items[len(items)-1]; last.State != stCancelled {
		t.Errorf("取消之后 = %+v", last)
	}
	same(t, "取消后标题没变", e.title(t, 0), "甲")
	if len(e.reqs) != 4 {
		t.Errorf("取消之后不该再问模型，问了 %d 次", len(e.reqs))
	}
}

// 几个调用各改一项，加起来不止一项，也要先确认。
func TestSplitChangesNeedApproval(t *testing.T) {
	e := newEnv(t)
	second := tool("update_metadata", map[string]any{"reason": "x", "items": []any{map[string]any{"kind": "episode", "id": e.eps[1], "title": "乙"}}})
	second.ID = "c2"
	e.replies = []reply{use(e.titles("甲"), second), say("好")}
	e.send(t, "改")
	items := e.wait(t, Waiting)
	same(t, "合成一份清单", show(items[1:]), "changes:waiting:[某番 · 第 1 集 标题 >甲][某番 · 第 2 集 标题 >乙]")
	if err := e.Decide("c1", e.actor.UserID, 1, items[1].Version, true); err != nil {
		t.Fatal(err)
	}
	e.wait(t, Idle)
	same(t, "标题", e.title(t, 0)+e.title(t, 1), "甲乙")
}

// 列出清单之后别人改了同一集：点「应用」不能直接写，要按现在的内容重新列。
func TestStaleListIsShownAgain(t *testing.T) {
	e := newEnv(t)
	e.replies = []reply{use(e.titles("甲", "乙")), say("好")}
	e.send(t, "改")
	first := e.wait(t, Waiting)[1]
	if _, err := ops.New(ops.Deps{Store: e.st}).UpdateMetadata(ops.Op{Actor: e.actor, Tool: "update_metadata", Reason: "别人改的"},
		[]ops.Edit{{Kind: store.KindEpisode, ID: e.eps[0], Title: new("别人")}}); err != nil {
		t.Fatal(err)
	}
	if err := e.Decide("c1", e.actor.UserID, 1, first.Version, true); err != nil {
		t.Fatal(err)
	}
	again := e.wait(t, Waiting)[1]
	same(t, "重新列的清单", show([]UpdateItem{again}), "changes:waiting:内容刚刚变了，请重新核对[某番 · 第 1 集 标题 别人>甲][某番 · 第 2 集 标题 >乙]")
	same(t, "还没写库", e.title(t, 0), "别人")
	if err := e.Decide("c1", e.actor.UserID, 1, first.Version, true); !errors.Is(err, ErrNoPending) {
		t.Errorf("用旧清单点应用 err = %v", err)
	}
	if err := e.Decide("c1", e.actor.UserID, 1, again.Version, true); err != nil {
		t.Fatal(err)
	}
	e.wait(t, Idle)
	same(t, "标题", e.title(t, 0), "甲")
}

func TestStopAndNewMessageWhileWaiting(t *testing.T) {
	e := newEnv(t)
	e.replies = []reply{hang("我看看"), use(e.titles("甲", "乙")), say("那就不改了")}
	e.send(t, "第一句")
	e.answering(t)
	if err := e.Send("c1", e.actor, "插一句", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("回答时再发 err = %v", err)
	}
	e.Stop("c1", e.actor.UserID)
	same(t, "停止之后", show(e.wait(t, Idle)), "user::第一句\ntext::我看看\nnote::已停止")

	e.send(t, "第二句")
	e.wait(t, Waiting)
	e.send(t, "算了")
	items := e.wait(t, Idle)
	same(t, "对话", show(items[3:]), "user::第二句\nchanges:cancelled:[某番 · 第 1 集 标题 >甲][某番 · 第 2 集 标题 >乙]\nuser::算了\ntext::那就不改了")
	same(t, "标题没变", e.title(t, 0), "")
	msgs := e.reqs[2].Messages
	if msgs[1].Text != "我看看" || !msgs[4].Results[0].IsError || msgs[5].Text != "算了" {
		t.Errorf("发给模型的历史 = %+v", msgs)
	}
}

func TestNewConversationAndExpiry(t *testing.T) {
	e := newEnv(t, hang("没说完"), say("好"), say("好"))
	e.send(t, "旧的")
	e.answering(t)
	e.Reset("c1", e.actor.UserID)
	if items := e.wait(t, Idle); len(items) != 0 {
		t.Errorf("新对话里还有 %+v", items)
	}
	e.send(t, "新的")
	same(t, "新对话", show(e.wait(t, Idle)), "user::新的\ntext::好")
	if n := len(e.reqs[1].Messages); n != 1 {
		t.Errorf("新对话带上了旧内容：%d 条", n)
	}
	w := e.Watch("c1", e.actor.UserID+1)
	if u, _ := w.Next(t.Context()); len(u.Items) != 0 {
		t.Errorf("别的用户看到了 %+v", u)
	}
	w.Close()

	e.send(t, "再来")
	e.wait(t, Idle)
	e.now = func() time.Time { return time.Now().Add(keep + time.Minute) }
	if items := e.wait(t, Idle); len(items) != 0 {
		t.Errorf("过了 12 小时还在：%+v", items)
	}
}

func TestFailures(t *testing.T) {
	fail := func(text string, err error) reply {
		return func(_ context.Context, onText func(string)) (llm.Message, error) {
			onText(text)
			return llm.Message{Text: text}, err
		}
	}
	e := newEnv(t, fail("半句", errors.New("断了")), fail("不", llm.ErrRefused), say("在"))
	e.send(t, "一")
	same(t, "断开", show(e.wait(t, Idle)), "user::一\ntext::半句\nnote:failed:断了")
	e.send(t, "二")
	e.wait(t, Idle)
	e.send(t, "三")
	e.wait(t, Idle)
	var got []string
	for _, m := range e.reqs[2].Messages {
		got = append(got, m.Text)
	}
	same(t, "被拒绝的那句不再发", strings.Join(got, "|"), "一|半句|三")

	loop := newEnv(t)
	for range maxRounds + 5 {
		loop.replies = append(loop.replies, use(tool("list_gaps", map[string]any{"kind": "tmdb"})))
	}
	loop.send(t, "转圈")
	items := loop.wait(t, Idle)
	if last := items[len(items)-1]; len(loop.reqs) != maxRounds || !strings.Contains(last.Text, "20 轮") {
		t.Errorf("问了 %d 次，最后一条 %+v", len(loop.reqs), last)
	}

	none := newEnv(t)
	none.Config = func() llm.Config { return llm.Config{} }
	if err := none.Send("c1", none.actor, "在吗", nil); !errors.Is(err, ErrNoModel) {
		t.Errorf("没设置模型 err = %v", err)
	}
	for _, s := range []string{"", " \n", strings.Repeat("长", maxText+1)} {
		if err := e.Send("c1", e.actor, s, nil); !errors.Is(err, ErrText) {
			t.Errorf("消息长度 %d err = %v", len(s), err)
		}
	}
}

// 参数不合格时一项都不改，原因要让模型知道。
func TestInvalidEdit(t *testing.T) {
	e := newEnv(t)
	e.replies = []reply{use(tool("update_metadata", map[string]any{"reason": "x", "items": []any{map[string]any{"kind": "episode", "id": 999, "title": "甲"}}})), say("没有这一集")}
	e.send(t, "改")
	same(t, "对话", show(e.wait(t, Idle)), "user::改\ntool:failed:修改标题和简介\ntext::没有这一集")
	if r := e.reqs[1].Messages[2].Results[0]; !r.IsError || r.Text == "" {
		t.Errorf("结果 = %+v", r)
	}
}

// 开着哪一页就带上哪一页：模型看得到编号，用户看到的和记录里的还是原话。
func TestPageGoesWithTheQuestion(t *testing.T) {
	e := newEnv(t, nil, say("好了"), say("嗯"))
	e.replies[0] = use(e.titles("出发"))
	if err := e.Send("c1", e.actor, "补标题", &Page{Name: "某番", Info: "作品《某番》，编号 1"}); err != nil {
		t.Fatal(err)
	}
	items := e.wait(t, Idle)
	if items[0].Text != "补标题" || items[0].Page != "某番" {
		t.Errorf("用户看到的 = %+v", items[0])
	}
	sent := e.reqs[0].Messages[0].Text
	if !strings.Contains(sent, "作品《某番》，编号 1") || !strings.HasSuffix(sent, "补标题") {
		t.Errorf("模型收到的 = %q", sent)
	}
	if calls, _, _ := e.st.ListCalls(0, 1); len(calls) != 1 || calls[0].Prompt != "补标题" {
		t.Errorf("记录里的原话 = %+v", calls)
	}
	e.send(t, "谢谢")
	e.wait(t, Idle)
	last := e.reqs[2].Messages
	if last[0].Text != sent || last[len(last)-1].Text != "谢谢" {
		t.Error("前面的话不能变，没带页面时只发原话")
	}
}
