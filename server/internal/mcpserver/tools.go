package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/history"
	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func (s *Server) addTools() {
	add(s, tool{name: "search_library", title: "搜索媒体库", desc: "按名字搜媒体库里的作品、系列和人物，返回编号。"}, s.searchLibrary)
	add(s, tool{name: "get_work", title: "查看作品", desc: "一部作品和它每一集的信息、蜜柑对应和候选、所在系列。没有剧集时用 fill_metadata 拉取。" +
		fmt.Sprintf("一次最多给 %d 集，episodesTotal 比给出的多时，用 epFrom、epTo 取后面的。", maxEpisodes)}, s.getWork)
	add(s, tool{name: "list_watching", title: "查看在追的番", desc: "在追的番各看到哪了，能接着看的在前。nextEp 是接下来该看的集，没有这一项就是现在没有能看的；ready 是下好没看的集数，released 是有字幕组发布、还没下载的集数。总集数超过 28 的番，这几个数只算看到的位置附近 24 集。"}, s.listWatching)
	add(s, tool{name: "list_gaps", title: "列出缺什么",
		desc:  "列出缺内容的作品或剧集：episode_title 缺中文标题，episode_summary 缺单集简介，work_summary 缺作品简介，mikan_pending 蜜柑番剧待确认，tmdb 没有 TMDB 对应。还没放送的集缺标题很正常。",
		enums: map[string][]any{"kind": {store.GapEpisodeTitle, store.GapEpisodeSummary, store.GapWorkSummary, store.GapMikan, store.GapTmdb}},
	}, s.listGaps)
	add(s, tool{name: "search_bgm", title: "搜索 bgm", desc: "在 bgm 上按名字搜动画，库里没有的也能搜到。workId 有值就是已经在库里。"}, s.searchBgm)
	add(s, tool{name: "search_mikan", title: "搜索蜜柑番剧", desc: "在蜜柑计划上按名字搜番剧，返回蜜柑番剧 ID，用来看有没有下载源。" +
		"刚开播的番蜜柑可能还没建番剧页，这时 results 是空的，releases 是按名字搜到的发布数，releaseTitles 是其中几条的标题。这样的番加进库里后会自动按名字找发布，不用 set_mikan。"}, s.searchMikan)
	add(s, tool{name: "list_tasks", title: "查看下载任务", desc: "下载任务的状态、进度和失败原因，新的在前。",
		enums: map[string][]any{"status": {"", store.TaskWaiting, store.TaskDownloading, store.TaskPaused, store.TaskCompleted, store.TaskFailed}},
	}, s.listTasks)
	add(s, tool{name: "get_status", title: "查看连接状态", desc: "各数据源、下载器、bgm 账号的连接状态，以及上次同步的时间。"}, s.getStatus)
	add(s, tool{name: "list_changes", title: "查看修改记录", desc: "谁在什么时候、为什么、把什么改成了什么，新的在前。撤销时要用这里的 record 或 change 编号。"}, s.listChanges)
	add(s, tool{name: "list_history", title: "查看改动记录", desc: "番、视频、收藏、下载、看完没有的每次变化，新的在前：什么时候、谁（用户、AI、后台）、在做什么、从什么改成什么。" +
		"查「这一集怎么不对了」「视频去哪了」用它。只留最近 180 天；这里的编号不能拿去撤销。"}, s.listHistory)

	add(s, tool{name: "update_metadata", title: "修改标题和简介", kind: edit,
		desc: fmt.Sprintf("改作品或剧集的中文标题、简介，一次最多 %d 项。改过的内容不会被 bgm 同步冲掉。有一项不合格就整次不改。", ops.MaxEdits)}, s.updateMetadata)
	add(s, tool{name: "set_mikan", title: "更换蜜柑番剧", kind: edit, desc: "确认或更换一部作品对应的蜜柑番剧，之后从它拉取发布。"}, s.setMikan)
	add(s, tool{name: "assign_series", title: "修改所属系列", kind: edit, desc: "把作品加入已有系列（seriesId）、放进新建的系列（newSeries），或移出现在的系列（remove），三选一。"}, s.assignSeries)
	add(s, tool{name: "undo_changes", title: "撤销修改", kind: edit, desc: "撤销一整次修改（record）或其中一项（change），二选一。后来又改过的不会动。"}, s.undoChanges)

	add(s, tool{name: "fill_metadata", title: "补齐元数据", kind: maintain, desc: "从 bgm 和 TMDB 补一部作品空着的内容，已有的不动。要连外网，可能要等一两分钟。"}, s.fillMetadata)
	add(s, tool{name: "verify_files", title: "检查文件", kind: maintain, desc: "拿硬盘和媒体库逐个对照：哪些视频丢了、哪些在盘上但不在媒体库里、哪些可能绑错了集。被移动或改名的会自动认回来，别的都只列出来。"}, s.verifyFiles)
	add(s, tool{name: "backup", title: "立即备份", kind: maintain, desc: "把数据库和自己上传的图片备份一份到数据目录。每天已有一次自动备份。"}, s.backup)
}

func pageSize(n, def, most int) int {
	if n <= 0 {
		return def
	}
	return min(n, most)
}

// ---- 查询 ----

type seriesRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type workRow struct {
	ID        int64      `json:"id"`
	Title     string     `json:"title"`
	TitleOrig string     `json:"titleOrig,omitempty"`
	Year      int        `json:"year,omitempty"`
	Season    string     `json:"season,omitempty"`
	Status    string     `json:"status,omitempty"`
	Series    *seriesRef `json:"series,omitempty"`
}

func rowOf(w *store.Work) workRow {
	r := workRow{ID: w.ID, Title: w.TitleCN, TitleOrig: w.TitleOrig, Year: w.Year, Season: w.Season, Status: w.Status}
	if w.SeriesID > 0 {
		r.Series = &seriesRef{w.SeriesID, w.SeriesName}
	}
	return r
}

type searchIn struct {
	Q     string `json:"q" jsonschema:"要搜的名字"`
	Limit int    `json:"limit,omitempty" jsonschema:"每类最多几条，默认 20，最多 50"`
}

type personRow struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	NameOrig string   `json:"nameOrig,omitempty"`
	Roles    []string `json:"roles,omitempty"`
}

func (s *Server) searchLibrary(_ context.Context, c *call, in searchIn) (any, error) {
	q := strings.TrimSpace(in.Q)
	if q == "" {
		return nil, errors.New("q 不能为空")
	}
	limit := pageSize(in.Limit, 20, 50)
	works, err := s.Store.ListWorks(store.WorkFilter{Query: q, Limit: limit})
	if err != nil {
		return nil, err
	}
	all, err := s.Store.ListSeries()
	if err != nil {
		return nil, err
	}
	persons, err := s.People.Search(q, limit)
	if err != nil {
		return nil, err
	}
	out := struct {
		Works  []workRow   `json:"works"`
		Series []seriesRef `json:"series"`
		People []personRow `json:"people"`
	}{[]workRow{}, []seriesRef{}, []personRow{}}
	for i := range works {
		out.Works = append(out.Works, rowOf(&works[i]))
	}
	for _, sr := range all {
		if len(out.Series) < limit && strings.Contains(strings.ToLower(sr.Name), strings.ToLower(q)) {
			out.Series = append(out.Series, seriesRef{sr.ID, sr.Name})
		}
	}
	for _, p := range persons {
		out.People = append(out.People, personRow{p.ID, p.Name, p.NameOrig, p.Tags})
	}
	c.count = len(out.Works) + len(out.Series) + len(out.People)
	return out, nil
}

type getWorkIn struct {
	ID               int64   `json:"id" jsonschema:"作品编号"`
	EpisodeSummaries bool    `json:"episodeSummaries,omitempty" jsonschema:"带上每一集的简介，默认只说有没有"`
	EpFrom           float64 `json:"epFrom,omitempty" jsonschema:"只要从这一集开始的正片"`
	EpTo             float64 `json:"epTo,omitempty" jsonschema:"只要到这一集为止的正片"`
}

const maxEpisodes = 200

type episodeRow struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	TitleOrig  string `json:"titleOrig,omitempty"`
	AirDate    string `json:"airDate,omitempty"`
	HasSummary bool   `json:"hasSummary"`
	Summary    string `json:"summary,omitempty"`
	Files      int    `json:"files"`
}

type mikanRow struct {
	ID         int64            `json:"id"`
	State      string           `json:"state"`
	Error      string           `json:"error,omitempty"`
	Candidates []mikanCandidate `json:"candidates,omitempty"`
}

type mikanCandidate struct {
	MikanID int64  `json:"mikanId"`
	Title   string `json:"title"`
	WorkID  int64  `json:"workId,omitempty"` // 已经对应到库里的哪部作品
}

func (s *Server) getWork(_ context.Context, c *call, in getWorkIn) (any, error) {
	w, err := s.Store.GetWork(in.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("没有编号 %d 的作品", in.ID)
	}
	if err != nil {
		return nil, err
	}
	eps, err := s.Store.ListEpisodes(w.ID)
	if err != nil {
		return nil, err
	}
	total := len(eps)
	if in.EpFrom > 0 || in.EpTo > 0 {
		eps = slices.DeleteFunc(eps, func(e store.Episode) bool {
			return e.Type != store.EpMain || e.EpNo < in.EpFrom || in.EpTo > 0 && e.EpNo > in.EpTo
		})
	}
	eps = eps[:min(len(eps), maxEpisodes)]
	files, err := s.Store.ListFilesByWork(w.ID)
	if err != nil {
		return nil, err
	}
	count := map[int64]int{}
	for _, f := range files {
		if f.Role != "sub" {
			count[f.EpisodeID]++
		}
	}
	mk := mikanRow{ID: w.MikanID, State: "没对应", Error: s.cleanError(w.SourceError)}
	switch w.SourceState {
	case "ok":
		mk.State = "已对应"
	case "pending":
		mk.State = "待确认"
	case store.SourceByName:
		mk.State = "蜜柑还没建番剧页，按名字找到了发布"
	}
	for _, cand := range w.SourceCandidates {
		mk.Candidates = append(mk.Candidates, mikanCandidate{MikanID: cand.MikanID, Title: cand.Title})
	}
	out := struct {
		workRow
		TitleFromBgm  string       `json:"titleFromBgm,omitempty"`
		Summary       string       `json:"summary"`
		AirDate       string       `json:"airDate,omitempty"`
		Studio        string       `json:"studio,omitempty"`
		BgmID         int64        `json:"bgmId,omitempty"`
		TmdbID        string       `json:"tmdbId,omitempty"`
		Mikan         mikanRow     `json:"mikan"`
		EpisodesTotal int          `json:"episodesTotal"`
		Episodes      []episodeRow `json:"episodes"`
	}{
		workRow: rowOf(w), Summary: meta.PlainText(w.Summary), AirDate: w.AirDate, Studio: w.Studio,
		BgmID: w.BgmSubjectID, TmdbID: w.TmdbID, Mikan: mk, EpisodesTotal: total, Episodes: []episodeRow{},
	}
	if w.TitleOverride != "" {
		out.TitleFromBgm = w.TitleAuto
	}
	for _, e := range eps {
		r := episodeRow{ID: e.ID, Name: store.EpisodeName(e.Type, e.EpNo), Title: e.Title, TitleOrig: e.TitleOrig,
			AirDate: e.AirDate, HasSummary: e.Summary != "", Files: count[e.ID]}
		if in.EpisodeSummaries {
			r.Summary = meta.PlainText(e.Summary)
		}
		out.Episodes = append(out.Episodes, r)
	}
	c.count = len(out.Episodes)
	return out, nil
}

type watchingRow struct {
	workRow
	NextEp   float64 `json:"nextEp,omitempty"`
	Halfway  bool    `json:"halfway,omitempty"` // nextEp 已经看了一部分
	Seen     int     `json:"seen"`
	Ready    int     `json:"ready"`
	Released int     `json:"released"`
	Total    int     `json:"total"`
}

func (s *Server) listWatching(_ context.Context, c *call, _ struct{}) (any, error) {
	works, err := s.Store.ListWorks(store.WorkFilter{UserID: c.actor.UserID, Collection: store.ColDoing})
	if err != nil {
		return nil, err
	}
	lights, err := s.Store.Lights(c.actor.UserID, works, time.Now())
	if err != nil {
		return nil, err
	}
	rows := make([]watchingRow, 0, len(works))
	for i := range works {
		l := lights[works[i].ID]
		n := func(cell byte) int { return strings.Count(l.Cells, string(cell)) }
		half := n(store.LightPartial)
		rows = append(rows, watchingRow{workRow: rowOf(&works[i]), NextEp: l.PlayEp, Halfway: half > 0,
			Seen: n(store.LightSeen), Ready: half + n(store.LightReady), Released: n(store.LightReleased), Total: l.Total})
	}
	slices.SortStableFunc(rows, func(a, b watchingRow) int { return cmp.Compare(min(b.Ready, 1), min(a.Ready, 1)) })
	c.count = len(rows)
	return map[string]any{"works": rows}, nil
}

type gapsIn struct {
	Kind   string `json:"kind" jsonschema:"缺哪一项"`
	WorkID int64  `json:"workId,omitempty" jsonschema:"只看这部作品，不填就是整个库"`
	Offset int    `json:"offset,omitempty" jsonschema:"跳过前面几条，翻页用"`
	Limit  int    `json:"limit,omitempty" jsonschema:"最多几条，默认 50，最多 200"`
}

type gapRow struct {
	WorkID    int64  `json:"workId"`
	Work      string `json:"work"`
	EpisodeID int64  `json:"episodeId,omitempty"`
	Episode   string `json:"episode,omitempty"`
	TitleOrig string `json:"titleOrig,omitempty"`
	AirDate   string `json:"airDate,omitempty"`
}

func (s *Server) listGaps(_ context.Context, c *call, in gapsIn) (any, error) {
	items, total, err := s.Store.ListGaps(in.Kind, in.WorkID, max(in.Offset, 0), pageSize(in.Limit, 50, 200))
	if err != nil {
		return nil, err
	}
	rows := make([]gapRow, len(items))
	for i, g := range items {
		rows[i] = gapRow(g)
	}
	c.count = len(rows)
	return map[string]any{"total": total, "items": rows}, nil
}

type nameIn struct {
	Q string `json:"q" jsonschema:"番剧名"`
}

type bgmRow struct {
	BgmID     int64   `json:"bgmId"`
	WorkID    int64   `json:"workId,omitempty"`
	Title     string  `json:"title"`
	TitleOrig string  `json:"titleOrig,omitempty"`
	AirDate   string  `json:"airDate,omitempty"`
	Format    string  `json:"format,omitempty"`
	Episodes  int     `json:"episodes,omitempty"`
	Score     float64 `json:"score,omitempty"`
	Summary   string  `json:"summary,omitempty"`
}

func (s *Server) searchBgm(ctx context.Context, c *call, in nameIn) (any, error) {
	q := strings.TrimSpace(in.Q)
	if q == "" {
		return nil, errors.New("q 不能为空")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	subs, err := s.SearchBgm(ctx, q, 10)
	if err != nil {
		return nil, fmt.Errorf("搜索 bgm 失败：%w", err)
	}
	rows := make([]bgmRow, len(subs))
	for i, x := range subs {
		rows[i] = bgmRow{BgmID: x.ID, Title: cmp.Or(x.NameCN, x.Name), TitleOrig: x.Name, AirDate: x.Date, Format: x.Platform,
			Episodes: x.MainEpisodes(), Score: x.Rating.Score, Summary: ops.Clip(meta.PlainText(x.Summary))}
		if w, err := s.Store.WorkByBgm(x.ID); err == nil && !w.Removed {
			rows[i].WorkID = w.ID
		}
	}
	c.count = len(rows)
	return map[string]any{"results": rows}, nil
}

func (s *Server) searchMikan(ctx context.Context, c *call, in nameIn) (any, error) {
	q := strings.TrimSpace(in.Q)
	if q == "" {
		return nil, errors.New("q 不能为空")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cands, err := s.SearchMikan(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("搜索蜜柑失败：%w", err)
	}
	rows := make([]mikanCandidate, len(cands))
	for i, x := range cands {
		rows[i] = mikanCandidate{MikanID: x.MikanID, Title: x.Title}
		if w, err := s.Store.WorkByMikan(x.MikanID); err == nil && !w.Removed {
			rows[i].WorkID = w.ID
		}
	}
	c.count = len(rows)
	out := map[string]any{"results": rows}
	if len(rows) == 0 {
		titles, err := s.MikanReleases(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("搜索蜜柑的发布失败：%w", err)
		}
		c.count = len(titles)
		out["releases"], out["releaseTitles"] = len(titles), titles[:min(len(titles), 10)]
	}
	return out, nil
}

type tasksIn struct {
	Status string `json:"status,omitempty" jsonschema:"只看这种状态，不填就是全部"`
	Limit  int    `json:"limit,omitempty" jsonschema:"最多几条，默认 50，最多 200"`
}

type taskRow struct {
	ID       int64   `json:"id"`
	Work     string  `json:"work"`
	Episode  string  `json:"episode"`
	Subgroup string  `json:"subgroup,omitempty"`
	Status   string  `json:"status"`
	Progress float64 `json:"progress"`
	Error    string  `json:"error,omitempty"`
	Updated  string  `json:"updated"`
}

func (s *Server) listTasks(_ context.Context, c *call, in tasksIn) (any, error) {
	list, err := s.Store.ListVisibleTasks(in.Status)
	if err != nil {
		return nil, err
	}
	rows := []taskRow{}
	for _, t := range list[:min(len(list), pageSize(in.Limit, 50, 200))] {
		rows = append(rows, taskRow{t.ID, t.WorkTitle, store.EpisodeName(t.EpisodeType, t.EpisodeNo), t.Subgroup, t.Status,
			t.Progress, s.cleanError(t.Error), t.UpdatedAt.Format(time.RFC3339)})
	}
	c.count = len(rows)
	return map[string]any{"total": len(list), "items": rows}, nil
}

const (
	stateOK    = "正常"
	stateBad   = "失败"
	stateUnset = "没设置"
)

type stateRow struct {
	Name  string `json:"name"`
	State string `json:"state"`
	At    string `json:"at,omitempty"`
}

func stateOf(name, errText string, at time.Time) stateRow {
	r := stateRow{Name: name, State: stateOK}
	if errText != "" {
		r.State = stateBad
	}
	if !at.IsZero() {
		r.At = at.UTC().Format(time.RFC3339)
	}
	return r
}

// getStatus 只说正常、失败、没设置；报错原文里可能带地址和密钥，要看去日志页。
func (s *Server) getStatus(ctx context.Context, c *call, _ struct{}) (any, error) {
	sources := []stateRow{}
	for _, x := range s.Status.All() {
		r := stateOf(x.Name, "", x.CheckedAt)
		if !x.OK {
			r.State = stateBad
		}
		sources = append(sources, r)
	}
	setting := func(key string) string {
		if v, _ := s.Store.GetSetting(key); strings.TrimSpace(v) == "" {
			return stateUnset
		}
		return "已设置"
	}
	var d struct {
		Active string `json:"active"`
	}
	_ = s.Store.GetJSON("downloaders", &d)
	if d.Active == "" {
		d.Active = "fake"
	}
	dl := stateRow{Name: d.Active, State: stateUnset}
	if a, err := s.Reg.Get(d.Active); err == nil {
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		dl.State = stateOK
		if a.Test(tctx) != nil {
			dl.State = stateBad
		}
	}
	acct := stateUnset
	if st := s.Account.State(); st.Bound {
		acct = stateOf("", st.LastErr, time.Time{}).State
	}
	sync, track := s.Syncer.State(), s.Tracker.State()
	c.count = len(sources)
	return map[string]any{
		"sources": sources, "downloader": dl, "bgmAccount": acct, "tmdbKey": setting("tmdbKey"),
		"catalogSync": stateOf("放送表同步", sync.LastErr, sync.LastAt), "updateCheck": stateOf("检测更新", track.LastErr, track.LastAt),
	}, nil
}

type changesIn struct {
	Before int64 `json:"before,omitempty" jsonschema:"只看编号比它小的记录，翻页用"`
	Limit  int   `json:"limit,omitempty" jsonschema:"最多几条记录，默认 20，最多 50"`
}

type changeRow struct {
	Change int64  `json:"change,omitempty"`
	Object string `json:"object"`
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
	Undone bool   `json:"undone,omitempty"`
}

func changeRows(cs []store.Change, whole bool) []changeRow {
	out := make([]changeRow, len(cs))
	for i, c := range cs {
		if !whole {
			c.Before, c.After = ops.Clip(c.Before), ops.Clip(c.After)
		}
		out[i] = changeRow{c.ID, c.Object, ops.FieldName(c.Field), c.Before, c.After, c.UndoneAt != ""}
	}
	return out
}

var statusName = map[string]string{store.CallRunning: "进行中", store.CallDone: "成功", store.CallFailed: "失败"}

type recordRow struct {
	Record  int64       `json:"record"`
	At      string      `json:"at"`
	By      string      `json:"by"`
	Model   string      `json:"model,omitempty"`
	Tool    string      `json:"tool"`
	Reason  string      `json:"reason,omitempty"`
	Status  string      `json:"status"`
	Result  string      `json:"result,omitempty"`
	Error   string      `json:"error,omitempty"`
	Changes []changeRow `json:"changes"`
}

func (s *Server) listChanges(_ context.Context, c *call, in changesIn) (any, error) {
	calls, more, err := s.Store.ListCalls(max(in.Before, 0), pageSize(in.Limit, 20, 50))
	if err != nil {
		return nil, err
	}
	rows := make([]recordRow, len(calls))
	for i, x := range calls {
		rows[i] = recordRow{x.ID, x.At, x.Source, x.Model, x.Tool, x.Reason, statusName[x.Status], x.Result, s.cleanError(x.Error), changeRows(x.Changes, false)}
	}
	c.count = len(rows)
	return map[string]any{"records": rows, "more": more}, nil
}

type historyIn struct {
	WorkID    int64 `json:"workId,omitempty" jsonschema:"只看这部作品，不填看全部"`
	EpisodeID int64 `json:"episodeId,omitempty" jsonschema:"只看这一集"`
	Before    int64 `json:"before,omitempty" jsonschema:"接着看更早的：填上次返回的 next"`
	Limit     int   `json:"limit,omitempty" jsonschema:"最多几项改动，默认 50，最多 200"`
}

type historyRow struct {
	At      string           `json:"at"`
	By      string           `json:"by"`
	Doing   string           `json:"doing,omitempty"`
	WorkID  int64            `json:"workId,omitempty"`
	Work    string           `json:"work,omitempty"`
	Changes []history.Change `json:"changes"`
}

func (s *Server) listHistory(_ context.Context, c *call, in historyIn) (any, error) {
	page, err := history.List(s.Store, store.EventFilter{
		Viewer: c.actor.UserID, WorkID: in.WorkID, EpisodeID: in.EpisodeID, Before: max(in.Before, 0), Limit: pageSize(in.Limit, 50, 200),
	})
	if err != nil {
		return nil, err
	}
	rows := make([]historyRow, len(page.Records))
	for i, r := range page.Records {
		for j := range r.Changes {
			x := &r.Changes[j]
			x.Before, x.After = ops.Clip(s.cleanError(x.Before)), ops.Clip(s.cleanError(x.After))
		}
		rows[i] = historyRow{r.At, r.Who, r.What, r.WorkID, r.Work, r.Changes}
	}
	c.count = len(rows)
	return map[string]any{"records": rows, "next": page.Next}, nil
}

// ---- 修改 ----

func (c *call) edited(res *ops.Result, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	c.result, c.record = res, res.CallID
	return struct {
		Record    int64       `json:"record,omitempty"`
		Preview   bool        `json:"preview,omitempty"`
		Changes   []changeRow `json:"changes"`
		Unchanged int         `json:"unchanged,omitempty"`
		Conflicts []string    `json:"conflicts,omitempty"`
	}{res.CallID, c.preview, changeRows(res.Changes, c.whole), res.Unchanged, res.Conflicts}, nil
}

type updateIn struct {
	Items   []updateItem `json:"items" jsonschema:"要改的作品和剧集，同一个对象只写一项"`
	Reason  string       `json:"reason" jsonschema:"为什么改，一句话"`
	Preview bool         `json:"preview,omitempty" jsonschema:"只看会改什么，不写库"`
}

type updateItem struct {
	Kind    string  `json:"kind" jsonschema:"work 是作品，episode 是剧集"`
	ID      int64   `json:"id" jsonschema:"作品编号或剧集编号"`
	Title   *string `json:"title,omitempty" jsonschema:"新标题；不填就不动，空字符串是恢复成 bgm 的内容"`
	Summary *string `json:"summary,omitempty" jsonschema:"新简介；不填就不动，空字符串是恢复成 bgm 的内容"`
}

func (s *Server) updateMetadata(_ context.Context, c *call, in updateIn) (any, error) {
	op, err := c.op(in.Reason, in.Preview)
	if err != nil {
		return nil, err
	}
	edits := make([]ops.Edit, len(in.Items))
	for i, it := range in.Items {
		edits[i] = ops.Edit(it)
	}
	return c.edited(s.Ops.UpdateMetadata(op, edits))
}

type setMikanIn struct {
	WorkID  int64  `json:"workId" jsonschema:"作品编号"`
	MikanID int64  `json:"mikanId" jsonschema:"蜜柑番剧 ID，0 是清除对应"`
	Reason  string `json:"reason" jsonschema:"为什么改，一句话"`
	Preview bool   `json:"preview,omitempty" jsonschema:"只看会改什么，不写库"`
}

func (s *Server) setMikan(_ context.Context, c *call, in setMikanIn) (any, error) {
	op, err := c.op(in.Reason, in.Preview)
	if err != nil {
		return nil, err
	}
	return c.edited(s.Ops.SetMikan(op, in.WorkID, in.MikanID))
}

type assignIn struct {
	WorkIDs   []int64 `json:"workIds" jsonschema:"作品编号，按想要的先后顺序"`
	SeriesID  int64   `json:"seriesId,omitempty" jsonschema:"加入这个系列，排在最后"`
	NewSeries string  `json:"newSeries,omitempty" jsonschema:"新建系列的名字"`
	Remove    bool    `json:"remove,omitempty" jsonschema:"移出现在的系列"`
	Reason    string  `json:"reason" jsonschema:"为什么改，一句话"`
	Preview   bool    `json:"preview,omitempty" jsonschema:"只看会改什么，不写库"`
}

func (s *Server) assignSeries(_ context.Context, c *call, in assignIn) (any, error) {
	op, err := c.op(in.Reason, in.Preview)
	if err != nil {
		return nil, err
	}
	return c.edited(s.Ops.AssignSeries(op, in.WorkIDs, ops.SeriesTarget{ID: in.SeriesID, NewName: in.NewSeries, Remove: in.Remove}))
}

type undoIn struct {
	Record  int64  `json:"record,omitempty" jsonschema:"撤销这一整次修改"`
	Change  int64  `json:"change,omitempty" jsonschema:"只撤销这一项"`
	Reason  string `json:"reason" jsonschema:"为什么撤销，一句话"`
	Preview bool   `json:"preview,omitempty" jsonschema:"只看会改什么，不写库"`
}

func (s *Server) undoChanges(_ context.Context, c *call, in undoIn) (any, error) {
	op, err := c.op(in.Reason, in.Preview)
	if err != nil {
		return nil, err
	}
	if (in.Record > 0) == (in.Change > 0) {
		return nil, errors.New("record 和 change 要填且只能填一个")
	}
	if in.Record > 0 {
		return c.edited(s.Ops.UndoCall(op, in.Record))
	}
	return c.edited(s.Ops.Undo(op, in.Change))
}

// ---- 维护 ----

type fillIn struct {
	WorkID int64  `json:"workId" jsonschema:"作品编号"`
	Reason string `json:"reason" jsonschema:"为什么补，一句话"`
}

func (s *Server) fillMetadata(ctx context.Context, c *call, in fillIn) (any, error) {
	op, err := c.op(in.Reason, false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	res, record, err := s.Ops.FillMetadata(ctx, op, in.WorkID)
	c.record = record
	if err != nil {
		return nil, err
	}
	res.StillsError = s.cleanError(res.StillsError)
	c.text = fmt.Sprintf("核对 %d 集，补了 %d 张剧照", res.Episodes, res.Stills)
	return struct {
		Record int64 `json:"record"`
		ops.MetadataResult
	}{record, res}, nil
}

type reasonIn struct {
	Reason string `json:"reason" jsonschema:"为什么做，一句话"`
}

const maxMissing = 100

func (s *Server) verifyFiles(_ context.Context, c *call, in reasonIn) (any, error) {
	op, err := c.op(in.Reason, false)
	if err != nil {
		return nil, err
	}
	res, record, err := s.Ops.Verify(op)
	c.record = record
	if err != nil {
		return nil, err
	}
	c.text = ops.ScanText(res)
	type row struct {
		WorkID  int64  `json:"workId,omitempty"`
		Work    string `json:"work,omitempty"`
		File    string `json:"file"`
		Episode string `json:"episode,omitempty"`
		Suggest string `json:"suggest,omitempty"`
	}
	rows := []row{}
	for _, f := range res.Missing[:min(len(res.Missing), maxMissing)] {
		rows = append(rows, row{WorkID: f.WorkID, Work: f.WorkTitle, File: f.LogicalName})
	}
	extra := []row{}
	for _, f := range res.Extra[:min(len(res.Extra), maxMissing)] {
		extra = append(extra, row{WorkID: f.WorkID, Work: f.WorkTitle, File: f.Path, Episode: f.Episode})
	}
	doubt := []row{}
	for _, f := range res.Doubt[:min(len(res.Doubt), maxMissing)] {
		doubt = append(doubt, row{f.WorkID, f.WorkTitle, f.Path, f.Episode, f.Suggest})
	}
	return map[string]any{
		"record": record, "checked": res.Checked, "moved": res.Moved,
		"missingTotal": len(res.Missing), "missing": rows,
		"notInLibraryTotal": len(res.Extra), "notInLibrary": extra,
		"doubtfulTotal": len(res.Doubt), "doubtful": doubt,
	}, nil
}

func (s *Server) backup(_ context.Context, c *call, in reasonIn) (any, error) {
	op, err := c.op(in.Reason, false)
	if err != nil {
		return nil, err
	}
	b, record, err := s.Ops.Backup(op)
	c.record = record
	if err != nil {
		return nil, err
	}
	c.text = "备份到 " + b.Name
	return map[string]any{"record": record, "name": b.Name, "sizeBytes": b.Size}, nil
}
