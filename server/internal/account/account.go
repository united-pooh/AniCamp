// Package account 是 bgm 账号同步（A5 / D16）：可选绑定个人 token，收藏状态与看过的集双向同步；
// 默认本地为真——拉取时只补本地还没有状态的作品，不覆盖本地已有的选择。
package account

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/store"
)

type Sync struct {
	st     *store.Store
	bgm    *bgm.Client
	syncer *catalog.Syncer
	token  func() string

	mu    sync.Mutex
	state State
}

type State struct {
	Bound    bool      `json:"bound"`
	Username string    `json:"username"`
	LastPull time.Time `json:"lastPull"`
	LastErr  string    `json:"lastErr"`
}

func New(st *store.Store, b *bgm.Client, syncer *catalog.Syncer, token func() string) *Sync {
	return &Sync{st: st, bgm: b, syncer: syncer, token: token}
}

func (a *Sync) bound() bool { return strings.TrimSpace(a.token()) != "" }

func (a *Sync) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state
	st.Bound = a.bound()
	return st
}

func (a *Sync) setErr(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.state.LastErr = err.Error()
	} else {
		a.state.LastErr = ""
	}
}

// PushCollection 本地改了收藏状态 → 推到 bgm（异步；没绑定时什么都不做）。
func (a *Sync) PushCollection(w *store.Work, status string) {
	typ := bgm.CollectionType(status)
	if !a.bound() || w.BgmSubjectID == 0 || typ == 0 {
		return
	}
	go func(subject int64, title string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := a.bgm.SetCollection(ctx, subject, typ)
		a.setErr(err)
		if err != nil {
			logx.L("account").Warn("同步收藏到 bgm 失败", "work", title, "status", store.CollectionName(status), "err", err)
			return
		}
		logx.L("account").Info("收藏已同步到 bgm", "work", title, "status", store.CollectionName(status))
	}(w.BgmSubjectID, w.TitleCN)
}

// PushEpisode 本地标了看过 / 未看 → 推到 bgm 的章节收藏（异步）。
func (a *Sync) PushEpisode(w *store.Work, ep *store.Episode, finished bool) {
	if !a.bound() || w.BgmSubjectID == 0 || ep.BgmEpID == 0 {
		return
	}
	typ := 0
	if finished {
		typ = 2
	}
	go func(subject, epID int64, title string, epNo float64) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := a.bgm.MarkEpisodes(ctx, subject, []int64{epID}, typ)
		a.setErr(err)
		if err != nil {
			logx.L("account").Warn("同步看过的集到 bgm 失败", "work", title, "ep", epNo, "err", err)
		}
	}(w.BgmSubjectID, ep.BgmEpID, w.TitleCN, ep.EpNo)
}

type PullResult struct {
	Username string `json:"username"`
	Remote   int    `json:"remote"`
	Adopted  int    `json:"adopted"`  // 本地没有状态、采用了 bgm 的
	Imported int    `json:"imported"` // bgm 上在看、本地没有的作品，已导入
	Kept     int    `json:"kept"`     // 本地已有状态，保持本地
}

// Pull 从 bgm 拉收藏：本地没状态的作品采用 bgm 的状态；bgm 上「在看」而本地没有的作品导入进来。
func (a *Sync) Pull(ctx context.Context, userID int64) (*PullResult, error) {
	if !a.bound() {
		return nil, errNotBound
	}
	me, err := a.bgm.Me(ctx)
	if err != nil {
		a.setErr(err)
		return nil, err
	}
	cols, err := a.bgm.Collections(ctx, me.Username)
	if err != nil {
		a.setErr(err)
		return nil, err
	}
	local, err := a.st.Collections(userID)
	if err != nil {
		return nil, err
	}
	res := &PullResult{Username: me.Username, Remote: len(cols)}
	for _, c := range cols {
		status := bgm.CollectionStatus(c.Type)
		if status == "" {
			continue
		}
		w, err := a.st.WorkByBgm(c.SubjectID)
		if err != nil {
			if status != store.ColDoing {
				continue
			}
			id, err := a.syncer.ImportSubject(ctx, c.SubjectID)
			if err != nil {
				continue
			}
			res.Imported++
			_ = a.st.For(ctx).SetCollectionStatus(userID, id, status)
			continue
		}
		if w.Removed {
			continue // 移出媒体库的，bgm 上在看也不拉回来
		}
		if local[w.ID].Status != "" {
			res.Kept++
			continue
		}
		if a.st.For(ctx).SetCollectionStatus(userID, w.ID, status) == nil {
			res.Adopted++
		}
	}
	a.mu.Lock()
	a.state.Username = me.Username
	a.state.LastPull = time.Now()
	a.state.LastErr = ""
	a.mu.Unlock()
	return res, nil
}

// Start 绑定了 token 时每 6 小时拉一次（单管理员：用第一个用户）。
func (a *Sync) Start(ctx context.Context, userID func() int64) {
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if uid := userID(); a.bound() && uid > 0 {
					if _, err := a.Pull(store.Background(ctx, "同步 bgm 收藏"), uid); err != nil {
						logx.L("account").Warn("bgm 收藏同步失败", "err", err)
					}
				}
			}
		}
	}()
}

type notBound struct{}

func (notBound) Error() string { return "还没有在设置里填 bgm 个人 token" }

var errNotBound = notBound{}
