package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/meta/anilist"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/store"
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
	state   SyncState
}

type SyncState struct {
	Running  bool      `json:"running"`
	LastAt   time.Time `json:"lastAt"`
	LastErr  string    `json:"lastErr"`
	Works    int       `json:"works"`
	Progress string    `json:"progress"`
}

func NewSyncer(st *store.Store, b *bgm.Client, bd *BangumiData, al *anilist.Client) *Syncer {
	return &Syncer{st: st, bgm: b, bd: bd, al: al}
}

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
func (s *Syncer) Start(ctx context.Context) {
	go func() {
		last, _ := s.st.GetSetting("catalogSyncedAt")
		t, _ := time.Parse(time.RFC3339, last)
		if t.IsZero() || time.Since(t) > 12*time.Hour {
			s.runLogged(ctx)
		}
		ticker := time.NewTicker(12 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runLogged(ctx)
			}
		}
	}()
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

func (s *Syncer) runLogged(ctx context.Context) {
	n, err := s.SyncSeason(ctx)
	if err != nil {
		logx.L("catalog").Warn("元数据同步失败", "err", err)
	} else {
		logx.L("catalog").Info("元数据同步完成", "works", n)
	}
}

// SyncSeason 同步当季放送表里的全部作品。返回放送中作品数。
func (s *Syncer) SyncSeason(ctx context.Context) (int, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return 0, errors.New("同步已在进行")
	}
	s.running = true
	s.state.Progress = "读取 bangumi-data"
	s.mu.Unlock()

	var syncErr error
	count := 0
	defer func() {
		s.mu.Lock()
		s.running = false
		s.state.LastAt = time.Now()
		s.state.Works = count
		s.state.Progress = ""
		if syncErr != nil {
			s.state.LastErr = syncErr.Error()
		} else {
			s.state.LastErr = ""
		}
		s.mu.Unlock()
	}()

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
	sem := make(chan struct{}, 4)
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

	// 不在放送表里的「放送中」作品：完结了。
	prev, _ := s.st.ListWorks(store.WorkFilter{Airing: true})
	for _, w := range prev {
		if !airing[w.ID] && w.BgmSubjectID > 0 {
			_ = s.st.SetWorkStatus(w.ID, "FINISHED")
		}
	}

	s.setProgress("整理系列")
	if err := ClusterSeries(s.st); err != nil {
		warnings = append(warnings, "系列聚类失败："+err.Error())
	}

	s.setProgress("补精确放送时刻")
	if err := s.RefreshAiringTimes(ctx); err != nil {
		warnings = append(warnings, "AniList 放送时刻："+err.Error())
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

// ImportSubject 导入单个 bgm 条目（B6 远程搜索后添加、关联条目补全）。
func (s *Syncer) ImportSubject(ctx context.Context, bgmID int64) (int64, error) {
	_ = s.bd.Ensure(ctx)
	id, err := s.importSubject(ctx, bgmID, importOpts{episodes: true, relations: 2})
	if err != nil {
		return 0, err
	}
	_ = ClusterSeries(s.st)
	return id, nil
}

func (s *Syncer) importSubject(ctx context.Context, bgmID int64, o importOpts) (int64, error) {
	sub, err := s.bgm.Subject(ctx, bgmID)
	if err != nil {
		return 0, err
	}
	w := s.workFromSubject(sub, o)
	workID, err := s.st.UpsertWork(w)
	if err != nil {
		return 0, err
	}
	if o.episodes {
		if err := s.syncEpisodes(ctx, workID, bgmID); err != nil {
			return workID, err
		}
	}
	if o.relations > 0 {
		s.syncRelations(ctx, workID, bgmID, o.relations)
	}
	return workID, nil
}

func (s *Syncer) workFromSubject(sub *meta.Subject, o importOpts) *store.Work {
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
	switch {
	case o.airing:
		w.Status = "RELEASING"
	case sub.Date == "" || sub.Date > time.Now().Format("2006-01-02"):
		// 还没定档（没有首播日期）也算未开播，否则没日期的集会被当成「已播出」
		w.Status = "NOT_YET_RELEASED"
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
	_, err := s.syncEpisodesMode(ctx, workID, bgmID, false, 0)
	return err
}

// syncEpisodesMode 拉 bgm 章节表写进库。fill = 只补空字段（已有内容不动）；onlyBgmEp > 0 时只处理那一集。返回处理的集数。
func (s *Syncer) syncEpisodesMode(ctx context.Context, workID, bgmID int64, fill bool, onlyBgmEp int64) (int, error) {
	eps, err := s.bgm.Episodes(ctx, bgmID)
	if err != nil {
		return 0, err
	}
	n := 0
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
		ep := &store.Episode{
			WorkID: workID, BgmEpID: e.ID, Type: typ, Sort: e.Sort, EpNo: epNo,
			Title: strings.TrimSpace(e.NameCN), TitleOrig: strings.TrimSpace(e.Name),
			Summary: meta.PlainText(e.Desc), DurationSec: e.DurationSeconds, AirDate: e.Airdate,
		}
		if fill {
			_, err = s.st.FillEpisode(ep)
		} else {
			_, err = s.st.UpsertEpisode(ep)
		}
		if err != nil {
			return n, err
		}
		n++
	}
	if onlyBgmEp == 0 {
		if err := s.st.TouchEpisodes(workID); err != nil {
			return n, err
		}
	}
	return n, nil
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
	} else {
		sub, err := s.bgm.Subject(ctx, w.BgmSubjectID)
		if err != nil {
			return res, err
		}
		fresh := s.workFromSubject(sub, importOpts{airing: w.Status == "RELEASING", weekday: w.Weekday})
		if replace {
			if _, err := s.st.UpsertWork(fresh); err != nil {
				return res, err
			}
		} else if err := s.st.FillWork(w.ID, fresh); err != nil {
			return res, err
		}
		res.Work = true
	}
	n, err := s.syncEpisodesMode(ctx, w.ID, w.BgmSubjectID, !replace, onlyBgmEp)
	res.Episodes = n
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

// syncRelations 沿前传 / 续集补关联作品，供系列聚类（D13）。
func (s *Syncer) syncRelations(ctx context.Context, workID, bgmID int64, depth int) {
	rels, err := s.bgm.Relations(ctx, bgmID)
	if err != nil {
		return
	}
	for _, r := range rels {
		kind := meta.NormalizeRelation(r.Relation)
		if kind == "other" || r.Subject.Type != 2 {
			continue
		}
		relID := int64(0)
		if existing, err := s.st.WorkByBgm(r.Subject.ID); err == nil {
			relID = existing.ID
		} else {
			id, err := s.importSubject(ctx, r.Subject.ID, importOpts{relations: depth - 1})
			if err != nil {
				continue
			}
			relID = id
		}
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
	for alID, nodes := range sched {
		w := byAnilist[alID]
		eps, err := s.st.ListEpisodes(w.ID)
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
					_ = s.st.SetEpisodeAirAt(e.ID, n.AiringAt.Format(time.RFC3339))
				}
			}
			if latest.IsZero() || absDur(n.AiringAt.Sub(time.Now())) < absDur(latest.Sub(time.Now())) {
				latest = n.AiringAt
			}
		}
		if !latest.IsZero() {
			_ = s.st.SetAirTime(w.ID, latest.In(jst).Format("15:04"))
		}
	}
	return nil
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
