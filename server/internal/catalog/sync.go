package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/meta/anilist"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

// Syncer 把 bgm 放送表、条目、章节、关联条目同步进库，并用 bangumi-data 补中文名与外部 ID、
// AniList 补精确放送时刻（D3 / D21 / D24）。
type Syncer struct {
	st  *store.Store
	bgm *bgm.Client
	bd  *BangumiData
	al  *anilist.Client

	mu      sync.Mutex
	running bool
	again   bool // 这一轮结束后马上再跑一轮
	state   SyncState

	slots chan struct{} // 导入条目时同时在途的 bgm 请求

	OnImport func() // 每导入一部作品后调用，不能阻塞
}

// 导入时同时向 bgm 发几个请求。再多就不礼貌了，也容易被限流。
const bgmParallel = 6

type SyncState struct {
	Running  bool      `json:"running"`
	LastAt   time.Time `json:"lastAt"`
	LastErr  string    `json:"lastErr"`
	Works    int       `json:"works"`
	Progress string    `json:"progress"`
}

func NewSyncer(st *store.Store, b *bgm.Client, bd *BangumiData, al *anilist.Client) *Syncer {
	s := &Syncer{st: st, bgm: b, bd: bd, al: al, slots: make(chan struct{}, bgmParallel)}
	s.state.LastErr, _ = st.GetSetting(syncErrKey)
	return s
}

// 上次同步的失败原因也存一份：catalogSyncedAt 在只同步了一部分时也会写，重启后光看它分不出有没有缺。
const syncErrKey = "catalogSyncErr"

func (s *Syncer) BangumiData() *BangumiData { return s.bd }

func (s *Syncer) State() SyncState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	st.Running = s.running
	return st
}

func (s *Syncer) setProgress(p string) {
	s.mu.Lock()
	s.state.Progress = p
	s.mu.Unlock()
}

// Start 后台定时同步：启动时若从未同步或已过 12 小时就跑一次，之后每 12 小时一次。
// 还没有用户时不跑：这时代理还没填，由首次设置来触发。
func (s *Syncer) Start(ctx context.Context) {
	go func() {
		last, _ := s.st.GetSetting("catalogSyncedAt")
		t, _ := time.Parse(time.RFC3339, last)
		if (t.IsZero() || time.Since(t) > 12*time.Hour) && s.hasUsers() {
			s.runLogged(ctx)
		}
		ticker := time.NewTicker(12 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.hasUsers() {
					s.runLogged(ctx)
				}
			}
		}
	}()
}

func (s *Syncer) hasUsers() bool {
	n, err := s.st.CountUsers()
	return err == nil && n > 0
}

// Trigger 手动触发一次同步（设置页「立即同步」）。已在跑时直接返回。
func (s *Syncer) Trigger(ctx context.Context) bool {
	s.mu.Lock()
	busy := s.running
	s.mu.Unlock()
	if busy {
		return false
	}
	go s.runLogged(ctx)
	return true
}

// ProxyChanged 换了代理后调用：放送表已经同步好的不用再来一遍，否则用新代理重新同步。
// 正在跑的那一轮用的是旧代理，等它结束马上再跑一轮。
func (s *Syncer) ProxyChanged(ctx context.Context) {
	synced, _ := s.st.GetSetting("catalogSyncedAt")
	s.mu.Lock()
	running := s.running
	if running {
		s.again = true
	}
	needed := synced == "" || s.state.LastErr != ""
	s.mu.Unlock()
	if !running && needed {
		go s.runLogged(ctx)
	}
}

func (s *Syncer) runLogged(ctx context.Context) {
	for {
		n, err := s.SyncSeason(store.Background(ctx, "同步放送表"))
		if errors.Is(err, errSyncing) {
			return
		}
		if err != nil {
			logx.L("catalog").Warn("元数据同步失败", "err", err)
		} else {
			logx.L("catalog").Info("元数据同步完成", "works", n)
		}
		s.mu.Lock()
		again := s.again
		s.again = false
		s.mu.Unlock()
		if !again || ctx.Err() != nil {
			return
		}
	}
}

var errSyncing = errors.New("同步已在进行")

// SyncSeason 同步当季放送表里的全部作品。返回放送中作品数。
func (s *Syncer) SyncSeason(ctx context.Context) (int, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return 0, errSyncing
	}
	s.running = true
	s.state.Progress = "读取 bangumi-data"
	s.mu.Unlock()

	var syncErr error
	count := 0
	defer func() {
		lastErr := ""
		if syncErr != nil {
			lastErr = syncErr.Error()
		}
		_ = s.st.SetSetting(syncErrKey, lastErr)
		s.mu.Lock()
		s.running = false
		s.state.LastAt = time.Now()
		s.state.Works = count
		s.state.Progress = ""
		s.state.LastErr = lastErr
		s.mu.Unlock()
	}()

	ctx, span := trace.Start(ctx, "同步放送表")
	defer span.Finish()
	var warnings []string
	if err := s.bd.Ensure(ctx); err != nil {
		warnings = append(warnings, err.Error())
	}

	s.setProgress("读取 bgm 放送表")
	cal, err := s.bgm.Calendar(ctx)
	if err != nil {
		syncErr = fmt.Errorf("读取 bgm 放送表失败：%w", err)
		return 0, syncErr
	}
	type item struct {
		id      int64
		weekday int
	}
	var items []item
	seen := map[int64]bool{}
	for _, day := range cal {
		for _, it := range day.Items {
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			items = append(items, item{it.ID, day.Weekday.ID})
		}
	}

	airing := map[int64]bool{}
	var mu sync.Mutex
	var failed []string
	sem := make(chan struct{}, bgmParallel)
	var wg sync.WaitGroup
	done := 0
	for _, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(it item) {
			defer wg.Done()
			defer func() { <-sem }()
			workID, err := s.importSubject(ctx, it.id, importOpts{weekday: it.weekday, airing: true, episodes: true, relations: 2})
			mu.Lock()
			defer mu.Unlock()
			done++
			s.setProgress(fmt.Sprintf("同步作品 %d / %d", done, len(items)))
			if err != nil {
				failed = append(failed, fmt.Sprintf("%d：%v", it.id, err))
				return
			}
			airing[workID] = true
		}(it)
	}
	wg.Wait()
	count = len(airing)

	// 不在放送表里的「放送中」作品：完结了。还在表里、只是这次没取到的不算。
	today := time.Now().Format("2006-01-02")
	prev, _ := s.st.ListWorks(store.WorkFilter{Airing: true})
	for _, w := range prev {
		if w.BgmSubjectID > 0 && !seen[w.BgmSubjectID] {
			_ = s.st.For(ctx).EndAiring(w.ID, today)
		}
	}
	// 放送表列不全：章节表里还有没播的集，就还在播
	if err := s.st.For(ctx).KeepAiring(today); err != nil {
		warnings = append(warnings, "整理放送状态："+err.Error())
	}

	s.setProgress("整理系列")
	if err := ClusterSeries(s.st.For(ctx)); err != nil {
		warnings = append(warnings, "系列聚类失败："+err.Error())
	}

	s.setProgress("补精确放送时刻")
	if err := s.RefreshAiringTimes(ctx); err != nil {
		warnings = append(warnings, "AniList 放送时刻："+err.Error())
	}

	if n, err := s.st.PruneReleases(time.Now().AddDate(0, 0, -30)); err != nil {
		warnings = append(warnings, "清理旧的发布列表："+err.Error())
	} else if n > 0 {
		logx.L("catalog").Info("清掉了很久没用的发布列表", "releases", n)
	}

	_ = s.st.SetSetting("catalogSyncedAt", time.Now().UTC().Format(time.RFC3339))
	if len(failed) > 0 {
		max := len(failed)
		if max > 3 {
			max = 3
		}
		warnings = append(warnings, fmt.Sprintf("%d 部作品同步失败（%s）", len(failed), strings.Join(failed[:max], "；")))
	}
	if len(warnings) > 0 {
		syncErr = errors.New(strings.Join(warnings, "；"))
	}
	return count, syncErr
}

type importOpts struct {
	weekday   int
	airing    bool
	episodes  bool
	relations int // 沿前传 / 续集追几层
}

// ImportSubject 把一个 bgm 条目加进媒体库（B6）。以前移出过的加回来，进度和收藏还在。
func (s *Syncer) ImportSubject(ctx context.Context, bgmID int64) (int64, error) {
	if w, err := s.st.WorkByBgm(bgmID); err == nil && w.Removed {
		return w.ID, s.st.For(ctx).AddWork(w.ID)
	}
	_ = s.bd.Ensure(ctx)
	id, err := s.importSubject(ctx, bgmID, importOpts{episodes: true, relations: 2})
	if err != nil {
		return 0, err
	}
	_ = ClusterSeries(s.st.For(ctx))
	return id, s.st.For(ctx).AddWork(id)
}

func (s *Syncer) importSubject(ctx context.Context, bgmID int64, o importOpts) (int64, error) {
	if w, err := s.st.WorkByBgm(bgmID); err == nil && (w.Removed || w.BgmSubjectID != bgmID) {
		return w.ID, nil // 用户移出去的、已经并到别的作品上的，不更新也不重建
	}
	ctx, span := trace.Start(ctx, "导入条目", "bgmId", bgmID)
	defer span.Finish()
	// 三份数据互不依赖，一起取；写库仍按 作品 → 章节 → 关联 的顺序
	var sub *meta.Subject
	var eps []meta.Episode
	var rels []meta.Relation
	var epsErr error
	g, gctx := errgroup.WithContext(ctx)
	g.Go(s.slot(gctx, func() (err error) { sub, err = s.bgm.Subject(gctx, bgmID); return }))
	if o.episodes {
		g.Go(s.slot(gctx, func() error { eps, epsErr = s.bgm.Episodes(gctx, bgmID); return nil }))
	}
	if o.relations > 0 {
		g.Go(s.slot(gctx, func() error { rels, _ = s.bgm.Relations(gctx, bgmID); return nil }))
	}
	if err := g.Wait(); err != nil {
		return 0, err
	}
	w := s.workFromSubject(sub, eps, o)
	workID, err := s.st.For(ctx).UpsertWork(w)
	if err != nil {
		return 0, err
	}
	if o.episodes {
		if epsErr != nil {
			return workID, epsErr
		}
		if _, err := s.saveEpisodes(ctx, workID, eps, false, 0); err != nil {
			return workID, err
		}
	}
	s.saveRelations(ctx, workID, rels, o.relations)
	if s.OnImport != nil {
		s.OnImport()
	}
	return workID, nil
}

// slot 让 fn 排到空位再跑，所有导入合起来同时在途的请求不超过 bgmParallel。
func (s *Syncer) slot(ctx context.Context, fn func() error) func() error {
	return func() error {
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
			return fn()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Syncer) workFromSubject(sub *meta.Subject, eps []meta.Episode, o importOpts) *store.Work {
	bd, _ := s.bd.Get(sub.ID)
	w := &store.Work{
		BgmSubjectID: sub.ID,
		AnilistID:    bd.AnilistID,
		TitleCN:      PickTitle(sub.NameCN, bd.ZhHans, sub.Name),
		TitleOrig:    sub.Name,
		CoverURL:     firstNonEmpty(sub.Images.Large, sub.Images.Common, sub.Images.Medium),
		AirDate:      sub.Date,
		Summary:      meta.PlainText(sub.Summary),
		Rating:       sub.Rating.Score,
		Popularity:   sub.Collection.Doing + sub.Collection.Collect + sub.Collection.Wish,
		Studio:       firstNonEmpty(sub.InfoboxValue("动画制作"), sub.InfoboxValue("制作")),
		Format:       sub.Platform,
		MikanID:      bd.MikanID,
		TmdbID:       bd.TmdbID,
		MalID:        bd.MalID,
		AirEnd:       dateOnly(bd.End),
	}
	w.EpisodesCount = sub.TotalEpisodes
	if w.EpisodesCount == 0 {
		w.EpisodesCount = sub.Eps
	}
	if t, err := time.Parse("2006-01-02", sub.Date); err == nil {
		w.Year = t.Year()
		w.Season = seasonOf(t.Month())
		if o.weekday == 0 {
			wd := int(t.Weekday())
			if wd == 0 {
				wd = 7
			}
			w.Weekday = wd
		}
	}
	if o.weekday > 0 {
		w.Weekday = o.weekday
	}
	for _, t := range sub.Tags {
		if len(w.Tags) >= 8 {
			break
		}
		if t.Name != "" {
			w.Tags = append(w.Tags, t.Name)
		}
	}
	today := time.Now().Format("2006-01-02")
	switch {
	case o.airing:
		w.Status = "RELEASING"
	case sub.Date == "" || sub.Date > today:
		// 还没定档（没有首播日期）也算未开播，否则没日期的集会被当成「已播出」
		w.Status = "NOT_YET_RELEASED"
	case slices.ContainsFunc(eps, func(e meta.Episode) bool { return e.Type == store.EpMain && e.Airdate >= today }):
		w.Status = "RELEASING"
	default:
		w.Status = "FINISHED"
	}
	return w
}

// PickTitle 实现 D24 的作品名优先级：bgm 中文名 → bangumi-data 简中名 → 日文原名。
func PickTitle(nameCN, zhHans, name string) string {
	for _, t := range []string{nameCN, zhHans, name} {
		if t = strings.TrimSpace(t); t != "" {
			return t
		}
	}
	return ""
}

func seasonOf(m time.Month) string {
	switch {
	case m <= 3:
		return "WINTER"
	case m <= 6:
		return "SPRING"
	case m <= 9:
		return "SUMMER"
	default:
		return "FALL"
	}
}

func dateOnly(iso string) string {
	if len(iso) >= 10 {
		return iso[:10]
	}
	return iso
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// syncEpisodes 用 bgm 章节表覆盖本地章节（D21）。
func (s *Syncer) syncEpisodes(ctx context.Context, workID, bgmID int64) error {
	ctx, span := trace.Start(ctx, "同步章节表")
	defer span.Finish()
	eps, err := s.bgm.Episodes(ctx, bgmID)
	if err != nil {
		return err
	}
	_, err = s.saveEpisodes(ctx, workID, eps, false, 0)
	return err
}

// saveEpisodes 把 bgm 章节表写进库。fill = 只补空字段（已有内容不动）；onlyBgmEp > 0 时只处理那一集。返回处理的集数。
func (s *Syncer) saveEpisodes(ctx context.Context, workID int64, eps []meta.Episode, fill bool, onlyBgmEp int64) (int, error) {
	var list []*store.Episode
	for _, e := range eps {
		if onlyBgmEp > 0 && e.ID != onlyBgmEp {
			continue
		}
		typ := e.Type
		if typ > store.EpExtra {
			typ = store.EpExtra
		}
		epNo := e.Ep
		if typ != store.EpMain || epNo <= 0 {
			epNo = e.Sort
		}
		list = append(list, &store.Episode{
			WorkID: workID, BgmEpID: e.ID, Type: typ, Sort: e.Sort, EpNo: epNo,
			Title: strings.TrimSpace(e.NameCN), TitleOrig: strings.TrimSpace(e.Name),
			Summary: meta.PlainText(e.Desc), DurationSec: e.DurationSeconds, AirDate: e.Airdate,
		})
	}
	err := s.st.For(ctx).Batch(func(st *store.Store) error {
		save := st.UpsertEpisode
		if fill {
			save = st.FillEpisode
		}
		for _, ep := range list {
			if _, err := save(ep); err != nil {
				return err
			}
		}
		if onlyBgmEp == 0 {
			return st.TouchEpisodes(workID)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(list), nil
}

// MetadataResult 是一次「获取元数据」的结果。
type MetadataResult struct {
	Work     bool `json:"work"`     // 有没有处理作品本身的信息
	Episodes int  `json:"episodes"` // 处理了几集
}

// RefreshMetadata 用户点「获取元数据」：从 bgm 重新读作品信息和章节表。
//
//	replace = false  补齐缺少的：只填库里还是空的字段，已有的（包括你改过的）一概不动
//	replace = true   覆盖所有：以 bgm 为准整个重写（你在「作品设置」里改的名字另存，不受影响）
//
// onlyEpisode > 0 时只处理那一集，不碰作品本身的信息。
func (s *Syncer) RefreshMetadata(ctx context.Context, w *store.Work, replace bool, onlyEpisode int64) (MetadataResult, error) {
	var res MetadataResult
	if w.BgmSubjectID == 0 {
		return res, errors.New("这部作品没有 bgm 条目，没法从 bgm 获取元数据")
	}
	var onlyBgmEp int64
	if onlyEpisode > 0 {
		ep, err := s.st.GetEpisode(onlyEpisode)
		if err != nil || ep.WorkID != w.ID {
			return res, errors.New("找不到这一集")
		}
		if ep.BgmEpID == 0 {
			return res, errors.New("这一集没有 bgm 章节编号，没法单独获取")
		}
		onlyBgmEp = ep.BgmEpID
	}
	var sub *meta.Subject
	var eps []meta.Episode
	var epsErr error
	g, gctx := errgroup.WithContext(ctx)
	if onlyEpisode == 0 {
		g.Go(func() (err error) { sub, err = s.bgm.Subject(gctx, w.BgmSubjectID); return })
	}
	g.Go(func() error { eps, epsErr = s.bgm.Episodes(gctx, w.BgmSubjectID); return nil })
	if err := g.Wait(); err != nil {
		return res, err
	}
	if sub != nil {
		fresh := s.workFromSubject(sub, eps, importOpts{airing: w.Status == "RELEASING", weekday: w.Weekday})
		if replace {
			if _, err := s.st.For(ctx).UpsertWork(fresh); err != nil {
				return res, err
			}
		} else if err := s.st.For(ctx).FillWork(w.ID, fresh); err != nil {
			return res, err
		}
		res.Work = true
	}
	if epsErr != nil {
		return res, epsErr
	}
	var err error
	res.Episodes, err = s.saveEpisodes(ctx, w.ID, eps, !replace, onlyBgmEp)
	return res, err
}

// EnsureEpisodes 在打开作品页时补章节表：没有章节、或放送中且超过 6 小时没刷新。
func (s *Syncer) EnsureEpisodes(ctx context.Context, w *store.Work) error {
	if w.BgmSubjectID == 0 {
		return nil
	}
	last, _ := time.Parse(time.RFC3339, w.EpisodesAt)
	stale := last.IsZero() || (w.Status == "RELEASING" && time.Since(last) > 6*time.Hour)
	if !stale {
		return nil
	}
	return s.syncEpisodes(ctx, w.ID, w.BgmSubjectID)
}

// saveRelations 沿前传 / 续集补关联作品，供系列聚类（D13）。
func (s *Syncer) saveRelations(ctx context.Context, workID int64, rels []meta.Relation, depth int) {
	ids := make([]int64, len(rels))
	var g errgroup.Group
	for i, r := range rels {
		if meta.NormalizeRelation(r.Relation) == "other" || r.Subject.Type != 2 {
			continue
		}
		if existing, err := s.st.WorkByBgm(r.Subject.ID); err == nil {
			ids[i] = existing.ID
			continue
		}
		g.Go(func() error { // 导入不成的跳过，不影响别的
			if id, err := s.importSubject(ctx, r.Subject.ID, importOpts{relations: depth - 1}); err == nil {
				ids[i] = id
			}
			return nil
		})
	}
	_ = g.Wait()
	for i, r := range rels {
		kind, relID := meta.NormalizeRelation(r.Relation), ids[i]
		if relID == 0 || relID == workID {
			continue
		}
		switch kind {
		case "sequel":
			_ = s.st.UpsertRelation(workID, relID, "sequel")
			_ = s.st.UpsertRelation(relID, workID, "prequel")
		case "prequel":
			_ = s.st.UpsertRelation(workID, relID, "prequel")
			_ = s.st.UpsertRelation(relID, workID, "sequel")
		}
	}
}

// RefreshAiringTimes 用 AniList 放送时间表给放送中作品的每一集补精确时刻（D27）。
func (s *Syncer) RefreshAiringTimes(ctx context.Context) error {
	ctx, span := trace.Start(ctx, "补精确放送时刻")
	defer span.Finish()
	works, err := s.st.ListWorks(store.WorkFilter{Airing: true})
	if err != nil {
		return err
	}
	byAnilist := map[int64]store.Work{}
	var ids []int64
	for _, w := range works {
		if w.AnilistID > 0 {
			byAnilist[w.AnilistID] = w
			ids = append(ids, w.AnilistID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sched, err := s.al.Schedules(ctx, ids)
	if err != nil {
		return err
	}
	jst := JST()
	return s.st.For(ctx).Batch(func(st *store.Store) error {
		for alID, nodes := range sched {
			w := byAnilist[alID]
			eps, err := st.ListEpisodes(w.ID)
			if err != nil {
				continue
			}
			var mains []store.Episode
			for _, e := range eps {
				if e.Type == store.EpMain {
					mains = append(mains, e)
				}
			}
			var latest time.Time
			for _, n := range nodes {
				for _, e := range mains {
					if int(e.EpNo) == n.Episode {
						_ = st.SetEpisodeAirAt(e.ID, n.AiringAt.Format(time.RFC3339))
					}
				}
				if latest.IsZero() || absDur(n.AiringAt.Sub(time.Now())) < absDur(latest.Sub(time.Now())) {
					latest = n.AiringAt
				}
			}
			if !latest.IsZero() {
				_ = st.SetAirTime(w.ID, latest.In(jst).Format("15:04"))
			}
		}
		return nil
	})
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func JST() *time.Location {
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		return time.FixedZone("JST", 9*3600)
	}
	return loc
}
