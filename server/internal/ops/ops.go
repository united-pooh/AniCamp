// Package ops 是网页和 MCP 共用的维护操作：改动和记录写在同一个事务里，能预览、能撤销。
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
)

type Deps struct {
	Store   *store.Store
	Syncer  *catalog.Syncer
	Sources *source.Service
	Media   *media.Service
	Tasks   *tasks.Service
	Backups *backup.Service
}

type Service struct {
	st      *store.Store
	syncer  *catalog.Syncer
	sources *source.Service
	media   *media.Service
	tasks   *tasks.Service
	backups *backup.Service
	refresh func(workID int64) // 换了蜜柑番剧之后拉一次发布
}

func New(d Deps) *Service {
	s := &Service{st: d.Store, syncer: d.Syncer, sources: d.Sources, media: d.Media, tasks: d.Tasks, backups: d.Backups}
	s.refresh = s.RefreshReleases
	if err := s.st.FailRunningCalls("服务重启，没有跑完"); err != nil {
		logx.L("mcp").Warn("整理修改记录失败", "err", err)
	}
	return s
}

// RefreshReleases 在后台拉一次发布。同一部番同时只跑一个，失败由 source 记一次日志，这里不重复记。
func (s *Service) RefreshReleases(workID int64) {
	go func() {
		ctx, cancel := context.WithTimeout(store.Background(context.Background(), "查找下载源"), 3*time.Minute)
		defer cancel()
		_, _ = s.sources.Refresh(ctx, workID)
	}()
}

const FromWeb = "网页"

// Actor 是谁在操作。Model 和 Prompt 只有自带助手知道，外部客户端留空。
type Actor struct {
	UserID   int64
	Username string
	Source   string // 访问令牌的名字，或 FromWeb；自带助手留空
	Model    string
	Prompt   string
}

// Op 是一次操作：谁、用哪个工具、为什么。
type Op struct {
	Actor
	Tool    string
	Title   string // 工具给人看的名字
	Reason  string
	Args    string // JSON，只存进记录
	Preview bool   // 只算出会改什么，不写库
}

type Result struct {
	CallID    int64 // 预览和没有变化时为 0
	Changes   []store.Change
	Unchanged int      // 和现在一样、跳过的项数
	Conflicts []string // 撤销时后来又改过、没有动的
}

// source 是这次操作在改动记录里的署名。
func (op Op) source() *store.Source {
	src := &store.Source{UserID: op.UserID, Who: op.Username, Via: store.ViaAI, Client: op.Source, What: op.Title, Op: store.NewOp()}
	if op.Source == FromWeb {
		src.Via, src.Client = store.ViaWeb, ""
	}
	return src
}

func (op Op) call(status, result, errMsg string) *store.Call {
	return &store.Call{
		UserID: op.UserID, Username: op.Username, Source: op.Source, Model: op.Model, Prompt: logx.Redact(op.Prompt),
		Reason: logx.Redact(op.Reason), Tool: op.Tool, Args: logx.Redact(op.Args),
		Status: status, Result: result, Error: logx.RedactLinks(errMsg),
	}
}

// edit 是正在进行的一次修改。
type edit struct {
	st        *store.Store
	op        Op
	res       *Result
	refreshes []int64 // 提交后要重新拉发布的作品
}

func (e *edit) add(c store.Change) { e.res.Changes = append(e.res.Changes, c) }

var errPreview = errors.New("预览")

// change 在一个事务里跑完修改并写下记录：中途任何一步失败都整次不生效。
// 预览走的是同一条路，最后回滚，所以预览看到的就是真正会改的。
func (s *Service) change(op Op, run func(e *edit) error) (*Result, error) {
	e := &edit{op: op, res: &Result{Changes: []store.Change{}}}
	err := s.st.As(op.source()).Batch(func(st *store.Store) error {
		e.st = st
		if err := run(e); err != nil {
			return err
		}
		if op.Preview {
			return errPreview
		}
		if len(e.res.Changes) == 0 {
			return nil
		}
		id, err := st.InsertCall(op.call(store.CallDone, fmt.Sprintf("改了 %d 项", len(e.res.Changes)), ""))
		if err != nil {
			return fmt.Errorf("修改记录写不进去，没有改动：%w", err)
		}
		e.res.CallID = id
		for i := range e.res.Changes {
			c := &e.res.Changes[i]
			c.CallID = id
			if c.ID, err = st.InsertChange(c); err != nil {
				return fmt.Errorf("修改记录写不进去，没有改动：%w", err)
			}
		}
		return nil
	})
	if errors.Is(err, errPreview) {
		return e.res, nil
	}
	if err != nil {
		if !op.Preview {
			s.recordFailure(op, err)
		}
		return nil, err
	}
	for _, id := range e.refreshes {
		s.refresh(id)
	}
	return e.res, nil
}

func (s *Service) recordFailure(op Op, cause error) {
	if _, err := s.st.InsertCall(op.call(store.CallFailed, "", cause.Error())); err != nil {
		logx.L("mcp").Warn("修改记录写不进去", "tool", op.Tool, "err", err)
	}
}

// tracked 跑一个要等一阵子的维护操作：先记「进行中」，记不下来就不执行；跑完再写结果。
func (s *Service) tracked(op Op, run func() (result string, err error)) (int64, error) {
	id, err := s.st.InsertCall(op.call(store.CallRunning, "", ""))
	if err != nil {
		return 0, fmt.Errorf("修改记录写不进去，没有执行：%w", err)
	}
	status, errMsg := store.CallDone, ""
	result, err := run()
	if err != nil {
		status, errMsg = store.CallFailed, logx.RedactLinks(err.Error())
	}
	if ferr := s.st.FinishCall(id, status, result, errMsg); ferr != nil {
		logx.L("mcp").Warn("修改记录写不进去", "tool", op.Tool, "record", id, "err", ferr)
	}
	return id, err
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
