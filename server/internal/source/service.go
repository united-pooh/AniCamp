package source

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

// Service 负责「作品 → 下载源」的对应（D25）和拉取发布写进库。
type Service struct {
	st     *store.Store
	mikan  *Mikan
	rss    *RSS
	hub    *netx.Hub
	status *netx.StatusBoard

	globalExcludes func() []string

	mu       sync.Mutex
	inflight map[int64]*inflightRefresh
}

func NewService(st *store.Store, hub *netx.Hub, status *netx.StatusBoard, mikanDomain func() string, globalExcludes func() []string) *Service {
	return &Service{
		st:             st,
		mikan:          NewMikan(hub, status, mikanDomain),
		rss:            NewRSS(hub, status),
		hub:            hub,
		status:         status,
		globalExcludes: globalExcludes,
		inflight:       map[int64]*inflightRefresh{},
	}
}

func (s *Service) Mikan() *Mikan { return s.mikan }

var reNormalize = regexp.MustCompile(`[\s\p{P}\p{S}]+`)

func normalizeTitle(t string) string {
	return strings.ToLower(reNormalize.ReplaceAllString(t, ""))
}

// MapWork 给作品找对应的蜜柑番剧：bangumi-data 里的蜜柑 ID → 用中文名搜蜜柑 → 对不上进「待确认」。
func (s *Service) MapWork(ctx context.Context, w *store.Work) error {
	if w.SourceState == "ok" && w.MikanID > 0 {
		return nil
	}
	if w.MikanID > 0 {
		return s.st.SetWorkSource(w.ID, w.MikanID, "ok", nil, "")
	}
	ctx, span := trace.Start(ctx, "对应蜜柑番剧")
	defer span.Finish()
	var cands []Candidate
	var lastErr error
	for _, kw := range uniqueNonEmpty(w.TitleAuto, w.TitleCN, w.TitleOrig) {
		c, err := s.mikan.Search(ctx, kw)
		if err != nil {
			lastErr = err
			continue
		}
		if len(c) > 0 {
			cands = c
			break
		}
	}
	if len(cands) == 0 && lastErr != nil {
		state := ""
		if w.SourceState == store.SourceByName {
			state = w.SourceState // 只是这次没连上，之前找到的发布还算数
		}
		_ = s.st.SetWorkSource(w.ID, 0, state, nil, "搜索蜜柑失败："+lastErr.Error())
		return lastErr
	}
	want := map[string]bool{}
	for _, t := range []string{w.TitleAuto, w.TitleCN, w.TitleOrig} {
		if t != "" {
			want[normalizeTitle(t)] = true
		}
	}
	for _, c := range cands {
		if want[normalizeTitle(c.Title)] {
			return s.st.SetWorkSource(w.ID, c.MikanID, "ok", nil, "")
		}
	}
	if len(cands) == 1 {
		return s.st.SetWorkSource(w.ID, cands[0].MikanID, "ok", nil, "")
	}
	if len(cands) > 8 {
		cands = cands[:8]
	}
	sc := make([]store.SourceCandidate, 0, len(cands))
	for _, c := range cands {
		sc = append(sc, store.SourceCandidate{MikanID: c.MikanID, Title: c.Title})
	}
	if len(sc) == 0 {
		if w.SourceState == store.SourceByName {
			return nil // 还没有番剧页，继续按名字搜
		}
		return s.st.SetWorkSource(w.ID, 0, "pending", nil, notOnMikan)
	}
	return s.st.SetWorkSource(w.ID, 0, "pending", sc, "蜜柑上有多个同名番剧，请选一个")
}

const notOnMikan = "蜜柑上没搜到这部番，可以手动填蜜柑番剧 ID 或加一条自定义 RSS"

// ReleaseTitles 按名字在蜜柑搜发布，只给标题。
func (s *Service) ReleaseTitles(ctx context.Context, name string) ([]string, error) {
	items, err := s.mikan.SearchReleases(ctx, name)
	titles := make([]string, len(items))
	for i, it := range items {
		titles[i] = it.Title
	}
	return titles, err
}

// searchByName 按这部番的各个名字在蜜柑搜发布，只留标题里写的就是它的。
func (s *Service) searchByName(ctx context.Context, w *store.Work) ([]Item, error) {
	names := uniqueNonEmpty(w.TitleAuto, w.TitleCN, w.TitleOrig, w.TitleRomaji)
	found := make([][]Item, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { found[i], errs[i] = s.mikan.SearchReleases(ctx, name) })
	}
	wg.Wait()
	// 比首播早一个多月的是同名的老番；提前一两周放先行版的还收
	aired, _ := time.Parse("2006-01-02", w.AirDate)
	out := slices.DeleteFunc(slices.Concat(found...), func(it Item) bool {
		older := !aired.IsZero() && !it.PublishedAt.IsZero() && it.PublishedAt.Before(aired.AddDate(0, 0, -45))
		return older || !titleNames(it.Title, names)
	})
	if len(out) == 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// ConfirmSource 用户在待确认里选定（或手动填）蜜柑番剧 ID。mikanID = 0 表示清除对应。
func (s *Service) ConfirmSource(workID, mikanID int64) error { return Confirm(s.st, workID, mikanID) }

// Confirm 同 ConfirmSource，用传进来的 st，可以放在事务里。
func Confirm(st *store.Store, workID, mikanID int64) error {
	if mikanID <= 0 {
		return st.SetWorkSource(workID, 0, "", nil, "")
	}
	return st.SetWorkSource(workID, mikanID, "ok", nil, "")
}

func (s *Service) SearchMikan(ctx context.Context, keyword string) ([]Candidate, error) {
	return s.mikan.Search(ctx, keyword)
}

func uniqueNonEmpty(vals ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// RefreshResult 是一次拉取的结果。
type RefreshResult struct {
	WorkID      int64           `json:"workId"`
	Items       int             `json:"items"`
	New         []store.Release `json:"new"`
	Matched     int             `json:"matched"`
	Unmatched   int             `json:"unmatched"`
	Collections int             `json:"collections"`
	Excluded    int             `json:"excluded"`
	Errors      []string        `json:"errors"`
}

type inflightRefresh struct {
	done chan struct{}
	res  *RefreshResult
	err  error
}

// Refresh 拉这部作品所有下载源的发布并写进库。同一作品同时只跑一份；
// 后来的调用等那一份跑完并拿到同一个结果（否则「立即拉取」会显示「拉到 0 条」的假结果）。
func (s *Service) Refresh(ctx context.Context, workID int64) (*RefreshResult, error) {
	s.mu.Lock()
	if run, ok := s.inflight[workID]; ok {
		s.mu.Unlock()
		select {
		case <-run.done:
			return run.res, run.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	run := &inflightRefresh{done: make(chan struct{})}
	s.inflight[workID] = run
	s.mu.Unlock()
	res, err := s.refresh(ctx, workID)
	if err != nil && res == nil {
		logx.L("source").Warn("拉取发布失败", "workId", workID, "err", err)
	}
	s.mu.Lock()
	run.res, run.err = res, err
	delete(s.inflight, workID)
	close(run.done)
	s.mu.Unlock()
	return res, err
}

func (s *Service) refresh(ctx context.Context, workID int64) (*RefreshResult, error) {
	ctx, span := trace.Start(ctx, "拉取一部番的发布", "workId", workID)
	defer span.Finish()

	w, err := s.st.GetWork(workID)
	if err != nil {
		return nil, err
	}
	res := &RefreshResult{WorkID: workID, New: []store.Release{}, Errors: []string{}}

	if w.SourceState != "ok" {
		if err := s.MapWork(ctx, w); err != nil {
			res.Errors = append(res.Errors, err.Error())
		}
		if w, err = s.st.GetWork(workID); err != nil {
			return nil, err
		}
	}

	type sourced struct {
		Item
		origin string
	}
	type feed struct {
		origin, name string
		fetch        func() ([]Item, error)
		items        []Item
		err          error
	}
	var feeds []*feed
	if w.SourceState == "ok" && w.MikanID > 0 {
		feeds = append(feeds, &feed{origin: "mikan", name: "蜜柑", fetch: func() ([]Item, error) { return s.mikan.Bangumi(ctx, w.MikanID) }})
	}
	custom, _ := s.st.ListWorkRSS(workID)
	// 蜜柑没有它的番剧页就按名字搜；自己加过 RSS 的只听 RSS 的
	var byName *feed
	if w.MikanID == 0 && len(w.SourceCandidates) == 0 && len(custom) == 0 {
		byName = &feed{origin: "search", name: "蜜柑", fetch: func() ([]Item, error) { return s.searchByName(ctx, w) }}
		feeds = append(feeds, byName)
	}
	for _, f := range custom {
		feeds = append(feeds, &feed{origin: fmt.Sprintf("rss:%d", f.ID), name: RSSSourceName(f.URL), fetch: func() ([]Item, error) { return s.rss.Fetch(ctx, f.URL) }})
	}
	var wg sync.WaitGroup
	for _, f := range feeds {
		wg.Go(func() { f.items, f.err = f.fetch() })
	}
	wg.Wait()
	var all []sourced // 按下载源的顺序合：同一个种子以排在前面的为准
	for _, f := range feeds {
		if f.err != nil {
			res.Errors = append(res.Errors, f.name+"："+f.err.Error())
		}
		for _, it := range f.items {
			all = append(all, sourced{it, f.origin})
		}
	}
	res.Items = len(all)
	reason := "" // 待确认的原因，没有别的错误时留着给人看
	if w.SourceState == "pending" && len(custom) == 0 {
		reason = w.SourceError
	}
	if byName != nil && byName.err == nil {
		state := store.SourceByName
		reason = ""
		if len(byName.items) == 0 {
			state, reason = "pending", notOnMikan
		}
		if state != w.SourceState {
			if err := s.st.SetWorkSource(workID, 0, state, nil, reason); err != nil {
				return nil, err
			}
		}
	}

	excludes := compileExcludes(append(append([]string{}, s.globalExcludes()...), w.Excludes...))
	eps, err := s.st.ListEpisodes(workID)
	if err != nil {
		return nil, err
	}
	movie := onlyEpisode(w, eps)
	seen := map[string]bool{}
	var found []store.Release
	var unplaced []string // 对不上集数的：以前认错集数存下来的要撤掉
	for _, it := range all {
		key := it.Infohash
		if key == "" {
			key = it.Title
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if excluded(excludes, it.Title) {
			res.Excluded++
			continue
		}
		p := ParseTitle(it.Title, w.TitleCN, w.TitleOrig, w.TitleRomaji)
		var ep *store.Episode
		if p.IsCollection {
			// 合集挂在起始集上，集数范围另记，入库时按文件自己的集数分流。
			// 写了范围、起始集却对不上的（多半是按绝对集数写的下一季）跟单集一样不收；没写范围的「全集」挂第一集。
			if ep = matchEpisode(eps, p.EpNo); ep == nil && p.EpEnd == 0 {
				ep = firstMainEpisode(eps)
			}
		} else if p.EpNo == 0 {
			ep = movie
		} else {
			ep = matchEpisode(eps, p.EpNo)
		}
		if ep == nil {
			res.Unmatched++
			if it.Infohash != "" {
				unplaced = append(unplaced, it.Infohash)
			}
			continue
		}
		subgroup := it.Subgroup
		if subgroup == "" || strings.Contains(subgroup, "不明") {
			if p.Subgroup != "" {
				subgroup = p.Subgroup
			}
		}
		if subgroup == "" {
			subgroup = "未知字幕组"
		}
		rel := store.Release{
			EpisodeID: ep.ID, Subgroup: subgroup, Lang: p.Lang, Resolution: p.Resolution, Codec: p.Codec,
			Source: p.Source, SizeBytes: it.SizeBytes, Magnet: it.Magnet, TorrentURL: it.TorrentURL,
			Title: it.Title, Infohash: it.Infohash, Origin: it.origin,
		}
		if p.IsCollection {
			rel.Pack, rel.EpFrom, rel.EpTo = true, p.EpNo, p.EpEnd
		}
		if !it.PublishedAt.IsZero() {
			rel.PublishedAt = it.PublishedAt.UTC().Format(time.RFC3339)
		}
		found = append(found, rel)
	}
	err = s.st.Batch(func(st *store.Store) error {
		if err := st.DropUnusedReleases(workID, unplaced); err != nil {
			return err
		}
		for _, rel := range found {
			id, isNew, err := st.UpsertRelease(&rel)
			if err != nil {
				return err
			}
			if rel.Pack {
				// 合集不算「新发布」：不触发自动下载，也不给首页打「新」
				res.Collections++
				continue
			}
			res.Matched++
			if isNew {
				rel.ID = id
				res.New = append(res.New, rel)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	errMsg := reason
	if len(res.Errors) > 0 {
		errMsg = strings.Join(res.Errors, "；")
	}
	if err := s.st.TouchReleases(workID, errMsg); err != nil {
		return nil, err
	}
	lg := logx.L("source").With("workId", workID, "title", w.TitleCN)
	if len(res.Errors) > 0 {
		lg.Warn("拉取发布有错误", "items", res.Items, "errors", errMsg)
	} else {
		lg.Info("拉取发布", "items", res.Items, "new", len(res.New), "packs", res.Collections, "unmatched", res.Unmatched)
	}
	if len(res.Errors) > 0 && res.Items == 0 {
		return res, errors.New(errMsg)
	}
	return res, nil
}

// onlyEpisode 是剧场版那唯一的一集，它的发布标题不写集数。
// 还在播的番可能只是暂时只列出第 1 集，要总集数就是 1 才算。
func onlyEpisode(w *store.Work, eps []store.Episode) *store.Episode {
	if w.EpisodesCount != 1 && w.Status != "FINISHED" {
		return nil
	}
	var only *store.Episode
	for i := range eps {
		if eps[i].Type != store.EpMain {
			continue
		}
		if only != nil {
			return nil
		}
		only = &eps[i]
	}
	return only
}

func firstMainEpisode(eps []store.Episode) *store.Episode {
	var first *store.Episode
	for i := range eps {
		if eps[i].Type == store.EpMain && (first == nil || eps[i].Sort < first.Sort) {
			first = &eps[i]
		}
	}
	return first
}

func matchEpisode(eps []store.Episode, n float64) *store.Episode {
	if n <= 0 {
		return nil
	}
	for i := range eps {
		if eps[i].Type == store.EpMain && eps[i].EpNo == n {
			return &eps[i]
		}
	}
	for i := range eps {
		if eps[i].Type == store.EpMain && eps[i].Sort == n {
			return &eps[i]
		}
	}
	return nil
}

type excluder struct {
	re  *regexp.Regexp
	sub string
}

// compileExcludes 把排除词编成规则：能当正则就当正则（不区分大小写），否则按子串。
func compileExcludes(words []string) []excluder {
	var out []excluder
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if re, err := regexp.Compile("(?i)" + w); err == nil {
			out = append(out, excluder{re: re})
		} else {
			out = append(out, excluder{sub: strings.ToLower(w)})
		}
	}
	return out
}

func excluded(rules []excluder, title string) bool {
	lower := strings.ToLower(title)
	for _, r := range rules {
		if r.re != nil && r.re.MatchString(title) {
			return true
		}
		if r.sub != "" && strings.Contains(lower, r.sub) {
			return true
		}
	}
	return false
}
