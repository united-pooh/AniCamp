package tasks

import (
	"context"
	"errors"
	"time"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// askAgain 是下载器连不上时隔多久再问。
const askAgain = 10 * time.Second

// loginAgain 是登录被拒时隔多久再试：qBittorrent 连着失败 5 次会把 IP 封一小时。保存设置后不用等。
const loginAgain = 30 * time.Minute

// outage 记着一个下载器最近一次没给出结果的情况。只在 Tick 里用，不加锁。
type outage struct {
	adapter downloader.Adapter // 保存设置会换一个新的，换了就马上再问
	last    time.Time
	until   time.Time // 在这之前不问
	note    string
	down    bool
}

// notYet 是还没到再问的时候时要显示的原因；可以问就返回空串。
func (s *Service) notYet(a downloader.Adapter) string {
	if o := s.outages[a.Name()]; o != nil && o.adapter == a && s.now().Before(o.until) {
		return o.note
	}
	return ""
}

// noAnswer 记下这次没问到，返回要显示的原因。
func (s *Service) noAnswer(a downloader.Adapter, err error) string {
	o := s.outages[a.Name()]
	if o == nil || o.adapter != a {
		o = &outage{adapter: a}
		s.outages[a.Name()] = o
	}
	o.last = s.now()
	if !downloader.Unreachable(err) {
		return "下载器报错：" + err.Error()
	}
	o.note = offlineNote(err)
	o.until = o.last.Add(askAgain)
	if errors.Is(err, downloader.ErrLogin) {
		o.until = o.last.Add(loginAgain)
	}
	if !o.down {
		o.down = true
		logx.L("tasks").Warn("连不上下载器，下载保持原状", "downloader", a.Name(), "err", err)
	}
	return o.note
}

func offlineNote(err error) string { return "连不上下载器：" + downloader.Reason(err) }

func (s *Service) answered(a downloader.Adapter) {
	if o := s.outages[a.Name()]; o != nil && o.down {
		o.down = false
		logx.L("tasks").Info("下载器又连上了", "downloader", a.Name())
	}
}

// mayListLater 表示任务可能只是还没列出来：刚交出去的，或者下载器刚重启、还在载入。
func (s *Service) mayListLater(t *store.Task, a downloader.Adapter) bool {
	if t.Status == string(downloader.StatusWaiting) && s.now().Sub(t.UpdatedAt) < listGrace {
		return true
	}
	o := s.outages[a.Name()]
	return o != nil && s.now().Sub(o.last) < listGrace
}

// hold 让任务保持原状，只写上原因。t 是这一轮开始时读的，等回应的这段时间里可能已经被暂停或删掉，所以重新取一次。
func (s *Service) hold(ctx context.Context, t *store.Task, note string) {
	if t.Error == note && t.SpeedBps == 0 {
		return
	}
	cur, unlock, err := s.lockTask(t.ID)
	if err != nil {
		return
	}
	defer unlock()
	if cur.Status != string(downloader.StatusWaiting) && cur.Status != string(downloader.StatusDownloading) {
		return
	}
	cur.Error, cur.SpeedBps = note, 0
	if err := s.st.For(ctx).UpdateTaskState(cur); err != nil {
		logx.L("tasks").Warn("任务状态写不进去", "taskId", t.ID, "err", err)
	}
}
