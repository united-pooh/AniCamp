// Package assistant 是自带的聊天助手。对话只放在内存里；模型只能经 MCP 工具查和改媒体库，
// 一次改多项时由这里先列给用户看，用户点了「应用」才写库。
package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/united-pooh/anicamp/server/internal/llm"
	"github.com/united-pooh/anicamp/server/internal/ops"
)

const (
	Source    = "助手"
	maxRounds = 20
	maxText   = 4000
	keep      = 12 * time.Hour // 这么久没动静就清掉
)

// 对话的状态
const (
	Idle    = "idle"
	Running = "running"
	Waiting = "waiting" // 等用户点「应用」或「取消」
)

// Item 是对话里显示的一条。
type Item struct {
	Kind    string   `json:"kind"`           // user、text、tool、changes、note
	Page    string   `json:"page,omitempty"` // user 时是提问时开着的页面
	Text    string   `json:"text,omitempty"` // tool 时是工具的中文名；changes 时是出错或要重新核对的原因
	State   string   `json:"state,omitempty"`
	Changes []Change `json:"changes,omitempty"`
	Version int      `json:"version,omitempty"` // changes 每列一次换一个；点「应用」时要对得上，保证应用的就是看到的

	rev int
}

// tool 和 changes 的状态
const (
	stRunning   = "running"
	stDone      = "done"
	stFailed    = "failed"
	stWaiting   = "waiting"
	stApplied   = "applied"
	stCancelled = "cancelled"
)

type Change struct {
	Object string `json:"object"`
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Update 是发给页面的增量。Full 说明这是全部内容，页面上原来的都丢掉。
type Update struct {
	Full  bool         `json:"full"`
	State string       `json:"state"`
	Items []UpdateItem `json:"items"`
}

type UpdateItem struct {
	Index int `json:"i"`
	Item
}

// Page 是提问时开着的页面：Name 给人看，Info 给模型看。
type Page struct{ Name, Info string }

var (
	ErrBusy      = errors.New("还在回答上一条")
	ErrNoModel   = errors.New("还没有设置模型")
	ErrNoPending = errors.New("改动清单已经变了，请重新核对")
	ErrText      = errors.New("消息要填，最多 4000 字")
)

type Deps struct {
	Stream  func(ctx context.Context, cfg llm.Config, req llm.Request, onText func(string)) (llm.Message, error)
	Connect func(ctx context.Context, actor ops.Actor) (*mcp.ClientSession, error)
	Config  func() llm.Config // 没设置时 Model 为空
}

type Service struct {
	Deps
	now   func() time.Time
	mu    sync.Mutex
	convs map[string]*conv
}

func New(d Deps) *Service {
	return &Service{Deps: d, now: time.Now, convs: map[string]*conv{}}
}

// conv 是一段对话。history 是发给模型的，items 是给人看的。
type conv struct {
	mu       sync.Mutex
	userID   int64
	gen, rev int
	items    []Item
	history  []llm.Message
	system   string // 系统提示和工具在一段对话里不变，变了前面的思考内容会作废
	tools    []llm.Tool
	run      *run
	waiting  bool
	used     time.Time
	watchers int
	changed  chan struct{} // 有变化时关掉，换一个新的
}

type run struct {
	cancel context.CancelFunc
	done   chan struct{}
	decide chan bool
}

func (c *conv) bump() {
	c.rev++
	close(c.changed)
	c.changed = make(chan struct{})
}

// clear 换成一段新对话；正在跑的回答会停下，它之后的输出不再写进来。
func (c *conv) clear() {
	if c.run != nil {
		c.run.cancel()
	}
	c.run, c.waiting, c.items, c.history, c.tools, c.system = nil, false, nil, nil, nil, ""
	c.gen++
	c.bump()
}

// conv 取出这个编号的对话。编号不是这个用户的，就当成一段新的。
func (s *Service) conv(id string, userID int64) *conv {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, c := range s.convs {
		c.mu.Lock()
		if now.Sub(c.used) > keep {
			c.clear()
			if c.watchers == 0 {
				delete(s.convs, k)
			}
		}
		c.mu.Unlock()
	}
	c := s.convs[id]
	if c == nil {
		c = &conv{userID: userID, changed: make(chan struct{})}
		s.convs[id] = c
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.userID != userID {
		c.clear()
		c.userID = userID
	}
	c.used = now
	return c
}

// ---- 页面用的操作 ----

// Send 发一条消息并开始回答；回答在后台跑，页面刷新、关掉都不影响。
func (s *Service) Send(id string, actor ops.Actor, text string, page *Page) error {
	text = strings.TrimSpace(text)
	if n := utf8.RuneCountInString(text); n == 0 || n > maxText {
		return ErrText
	}
	cfg := s.Config()
	if cfg.Model == "" {
		return ErrNoModel
	}
	c := s.conv(id, actor.UserID)
	c.mu.Lock()
	if c.waiting { // 不点「应用」直接说别的，就是不要这份改动
		old := c.run
		old.cancel()
		c.mu.Unlock()
		<-old.done
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	if c.run != nil {
		return ErrBusy
	}
	actor.Source, actor.Model, actor.Prompt = Source, cfg.Model, text
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{cancel: cancel, done: make(chan struct{}), decide: make(chan bool, 1)}
	c.run = r
	t := &turn{s: s, c: c, r: r, cfg: cfg, actor: actor, start: len(c.history)}
	item, asked := Item{Kind: "user", Text: text}, text
	if page != nil {
		item.Page, asked = page.Name, fmt.Sprintf(pageNote, page.Info)+text
	}
	t.history = append(c.history[:len(c.history):len(c.history)], llm.Message{Role: llm.User, Text: asked})
	c.history = t.history
	c.bump()
	item.rev = c.rev
	c.items = append(c.items, item)
	go t.loop(ctx)
	return nil
}

// Test 用真正提问时的系统提示和工具问一句，模型不支持工具调用的话现在就会报错。
func (s *Service) Test(ctx context.Context, cfg llm.Config, actor ops.Actor) error {
	actor.Source, actor.Model = Source, cfg.Model
	cs, err := s.Connect(ctx, actor)
	if err != nil {
		return err
	}
	defer cs.Close()
	tools, _, err := toolDefs(ctx, cs)
	if err != nil {
		return err
	}
	_, err = s.Stream(ctx, cfg, llm.Request{System: s.prompt(), Tools: tools, Messages: []llm.Message{{Role: llm.User, Text: "这是连接测试，只回答「好」。"}}}, func(string) {})
	return err
}

func (s *Service) prompt() string { return fmt.Sprintf(systemPrompt, s.now().Format("2006-01-02")) }

func (s *Service) Stop(id string, userID int64) {
	c := s.conv(id, userID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run != nil {
		c.run.cancel()
	}
}

func (s *Service) Reset(id string, userID int64) {
	c := s.conv(id, userID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clear()
}

// Decide 应用或取消等着确认的改动。
func (s *Service) Decide(id string, userID int64, item, version int, apply bool) error {
	c := s.conv(id, userID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.waiting || item != len(c.items)-1 || c.items[item].Version != version {
		return ErrNoPending
	}
	c.waiting = false
	c.run.decide <- apply
	c.bump()
	return nil
}

// Watch 从头开始看一段对话：第一次 Next 给出全部内容，之后只给变了的。
func (s *Service) Watch(id string, userID int64) *Watcher {
	c := s.conv(id, userID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.watchers++
	return &Watcher{c: c, rev: -1}
}

type Watcher struct {
	c        *conv
	gen, rev int
}

func (w *Watcher) Close() {
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	w.c.watchers--
}

// Next 等到有变化再返回；ctx 结束时返回 false。
func (w *Watcher) Next(ctx context.Context) (Update, bool) {
	for {
		w.c.mu.Lock()
		if w.c.rev > w.rev {
			defer w.c.mu.Unlock()
			return w.take(), true
		}
		wait := w.c.changed
		w.c.mu.Unlock()
		select {
		case <-ctx.Done():
			return Update{}, false
		case <-wait:
		}
	}
}

func (w *Watcher) take() Update {
	c := w.c
	u := Update{Full: w.rev < 0 || c.gen != w.gen, State: Idle, Items: []UpdateItem{}}
	if c.waiting {
		u.State = Waiting
	} else if c.run != nil {
		u.State = Running
	}
	for i, it := range c.items {
		if u.Full || it.rev > w.rev {
			u.Items = append(u.Items, UpdateItem{i, it})
		}
	}
	w.gen, w.rev = c.gen, c.rev
	return u
}
