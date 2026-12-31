// Package history 把改动记录翻成人能看懂的话：谁、什么时候、把什么从什么改成了什么。
package history

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// Change 是一项改动。Before 空 = 原来没有。
type Change struct {
	Object string `json:"object"` // 哪一集；整部番的是空
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
	File   string `json:"file"` // 改的是哪个文件，同一集可能有几个版本
}

// Record 是一次操作里对一部番的改动。
type Record struct {
	ID      int64    `json:"id"`
	At      string   `json:"at"`
	Who     string   `json:"who"`
	What    string   `json:"what"`
	WorkID  int64    `json:"workId"`
	Work    string   `json:"work"`
	Changes []Change `json:"changes"`
}

type Page struct {
	Records []Record `json:"records"`
	Next    int64    `json:"next"` // 看更早的时从这里接着；0 = 没有了
}

// List 从新到旧列出改动，同一次操作的归在一起。
func List(st *store.Store, f store.EventFilter) (*Page, error) {
	events, more, err := st.ListEvents(f)
	if err != nil {
		return nil, err
	}
	n := namer{st: st, seen: map[string]string{}}
	page := &Page{Records: []Record{}}
	if more {
		page.Next = events[len(events)-1].ID
	}
	var op int64
	for _, e := range events {
		changes := n.describe(e)
		if len(changes) == 0 { // 只动了内部用的东西
			continue
		}
		if last := len(page.Records) - 1; last >= 0 && e.Op != 0 && e.Op == op && page.Records[last].WorkID == e.WorkID && page.Records[last].What == e.What {
			r := &page.Records[last]
			r.Changes = append(changes, r.Changes...) // 一次操作里按发生的先后
			continue
		}
		op = e.Op
		page.Records = append(page.Records, Record{ID: e.ID, At: e.At, Who: who(e), What: e.What, WorkID: e.WorkID, Work: e.Work, Changes: changes})
	}
	return page, nil
}

func who(e store.Event) string {
	switch e.Via {
	case store.ViaWeb:
		return e.Who
	case store.ViaAI:
		return cmp.Or(e.Client, "AI 助手")
	case store.ViaAuto:
		return "后台"
	}
	return "没记下是谁"
}

// namer 把编号换成名字，同一个只查一次。
type namer struct {
	st   *store.Store
	seen map[string]string
}

func (n namer) lookup(kind string, id int64, find func() (string, error)) string {
	if id == 0 {
		return ""
	}
	key := kind + strconv.FormatInt(id, 10)
	if name, ok := n.seen[key]; ok {
		return name
	}
	name, err := find()
	if err != nil { // 已经删了
		name = fmt.Sprintf("#%d", id)
	}
	n.seen[key] = name
	return name
}

func (n namer) work(id int64) string {
	return n.lookup("work", id, func() (string, error) {
		w, err := n.st.GetWork(id)
		if err != nil {
			return "", err
		}
		return w.Name(), nil
	})
}

func (n namer) series(id int64) string {
	return n.lookup("series", id, func() (string, error) {
		s, err := n.st.GetSeries(id)
		if err != nil {
			return "", err
		}
		return s.Name, nil
	})
}

func (n namer) episode(id int64) string {
	return n.lookup("episode", id, func() (string, error) {
		e, err := n.st.GetEpisode(id)
		if err != nil {
			return "", err
		}
		return store.EpisodeName(e.Type, e.EpNo), nil
	})
}

type row map[string]any

func (r row) text(col string) string {
	switch v := r[col].(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

func (r row) num(col string) float64 { v, _ := r[col].(float64); return v }
func (r row) id(col string) int64    { return int64(r.num(col)) }
func (r row) on(col string) bool     { return r.num(col) != 0 }

func (n namer) describe(e store.Event) []Change {
	object := e.Episode
	if object == "" && e.EpisodeID != 0 {
		object = fmt.Sprintf("#%d", e.EpisodeID)
		if r := row(e.Before); e.Kind == store.EventEpisode && r["ep_no"] != nil {
			object = store.EpisodeName(int(r.num("type")), r.num("ep_no"))
		}
	}
	file := ""
	if e.Kind == store.EventFile && e.Action == store.EventEdit {
		file = path.Base(row(e.After).text("path"))
	}
	var out []Change
	put := func(field, before, after string) {
		if before != after {
			out = append(out, Change{object, field, before, after, file})
		}
	}
	if e.Action == store.EventEdit && e.Kind != store.EventSkip {
		// 顺序按 fields 里写的来；没写到的是以后新加的列，用列名顶着，总比不显示好
		known := fields[e.Kind]
		for _, f := range known {
			if _, changed := e.After[f.col]; changed && f.name != "" {
				put(f.name, f.show(n, e.Before), f.show(n, e.After))
			}
		}
		var rest []string
		for col := range e.After {
			if !slices.ContainsFunc(known, func(f field) bool { return f.col == col }) {
				rest = append(rest, col)
			}
		}
		slices.Sort(rest)
		for _, col := range rest {
			put(col, row(e.Before).text(col), row(e.After).text(col))
		}
		return out
	}
	before, after := n.whole(e.Kind, e.Before), n.whole(e.Kind, e.After)
	for i := range max(len(before), len(after)) {
		var b, a [2]string
		if i < len(before) {
			b = before[i]
		}
		if i < len(after) {
			a = after[i]
		}
		if e.Action == store.EventRemove {
			a[1] = gone[e.Kind]
		}
		put(cmp.Or(a[0], b[0]), b[1], a[1])
	}
	return out
}

// gone 是整个没有了时的说法，没写的留空。
var gone = map[string]string{
	store.EventWork: "已删除", store.EventEpisode: "已删除", store.EventFile: "已删除", store.EventTask: "已删除",
	store.EventSkip: "已删除", store.EventProgress: "已清除", store.EventMerge: "已拆开",
}

// whole 用一两项说清楚整行是什么，加入和删除时用。
func (n namer) whole(kind string, r row) [][2]string {
	if len(r) == 0 {
		return nil
	}
	switch kind {
	case store.EventWork:
		return [][2]string{{"作品", cmp.Or(r.text("title_override"), r.text("title_cn"), r.text("title_orig"))}}
	case store.EventEpisode:
		return [][2]string{{"剧集", cmp.Or(r.text("title_override"), r.text("title"), r.text("title_orig"), "有")}}
	case store.EventFile:
		name := "视频"
		if r.text("role") == store.RoleSub {
			name = "字幕"
		}
		return [][2]string{{name, r.text("path")}}
	case store.EventTask:
		return [][2]string{{"下载", taskStatus(r.text("status"))}}
	case store.EventCollection:
		var out [][2]string
		if s := r.text("status"); s != "" {
			out = append(out, [2]string{"收藏", store.CollectionName(s)})
		}
		if r.on("favorite") {
			out = append(out, [2]string{"最爱", "是"})
		}
		return out
	case store.EventProgress:
		if r.on("finished") {
			return [][2]string{{"观看", "看完"}}
		}
		return [][2]string{{"观看", "看到 " + clock(r.num("position_sec"))}}
	case store.EventSkip:
		name := "片头"
		if r.text("kind") == "ed" {
			name = "片尾"
		}
		return [][2]string{{name, clock(r.num("start_sec")) + "–" + clock(r.num("end_sec"))}}
	case store.EventMerge:
		return [][2]string{{"并入的作品", cmp.Or(r.text("title"), r.text("bgm_subject_id"))}}
	}
	return nil
}

// field 是一列在界面上的叫法；name 空 = 只有内部用，不显示。
type field struct {
	col, name string
	value     func(n namer, r row, col string) string // nil = 原样
}

func (f field) show(n namer, r row) string {
	if f.value == nil {
		return r.text(f.col)
	}
	return f.value(n, r, f.col)
}

func yesNo(yes, no string) func(namer, row, string) string {
	return func(_ namer, r row, col string) string {
		if r.on(col) {
			return yes
		}
		return no
	}
}

// filled 用于存着时间、编号的列：只说有没有。
func filled(yes, no string) func(namer, row, string) string {
	return func(_ namer, r row, col string) string {
		if s := r.text(col); s != "" && s != "0" {
			return yes
		}
		return no
	}
}

func words(names map[string]string) func(namer, row, string) string {
	return func(_ namer, r row, col string) string {
		s := r.text(col)
		return cmp.Or(names[s], s)
	}
}

// noZero 用于 0 就是没有的编号和数。
func noZero(_ namer, r row, col string) string {
	if !r.on(col) {
		return ""
	}
	return r.text(col)
}

func episodeType(_ namer, r row, col string) string {
	return map[int]string{store.EpMain: "正片", store.EpSP: "SP", store.EpOP: "OP", store.EpED: "ED", store.EpPV: "PV"}[int(r.num(col))]
}

var fields = map[string][]field{
	store.EventWork: {
		{"removed_at", "媒体库", filled("已移出", "已加入")},
		{"added_at", "", nil},
		{"title_override", "显示名", nil},
		{"title_cn", "标题", nil},
		{"title_orig", "原名", nil},
		{"title_romaji", "罗马字标题", nil},
		{"summary_override", "简介", nil},
		{"series_id", "系列", func(n namer, r row, col string) string { return n.series(r.id(col)) }},
		{"sort_order", "在系列里的顺序", nil},
		{"mikan_id", "蜜柑番剧", noZero},
		{"source_state", "下载源", words(map[string]string{"": "没有", "ok": "已确认", "pending": "待确认", "search": "按名字搜索"})},
		{"subgroup_pref", "偏好字幕组", nil},
		{"auto_download", "自动下载", yesNo("开", "关")},
		{"auto_ep_from", "自动下载从第几集", noZero},
		{"auto_ep_to", "自动下载到第几集", noZero},
		{"exclude_json", "排除词", func(_ namer, r row, col string) string {
			var list []string
			_ = json.Unmarshal([]byte(r.text(col)), &list)
			return strings.Join(list, " ")
		}},
		{"archive_dir", "文件夹", nil},
		{"status", "放送状态", words(map[string]string{"RELEASING": "放送中", "NOT_YET_RELEASED": "未放送", "FINISHED": "已完结"})},
		{"air_date", "首播", nil},
		{"air_end", "完结", nil},
		{"weekday", "", nil},
		{"year", "", nil},
		{"season", "", nil},
		{"episodes_count", "集数", noZero},
		{"studio", "制作", nil},
		{"format", "", nil},
		{"cover_custom", "海报", filled("自己换的", "默认")},
		{"banner_custom", "背景图", filled("自己换的", "默认")},
		{"cover_url", "", nil},
		{"banner_url", "", nil},
		{"accent_color", "", nil},
		{"bgm_subject_id", "bgm 条目", noZero},
		{"tmdb_id", "TMDB", nil},
		{"mal_id", "", nil},
		{"anilist_id", "", nil},
		{"id", "", nil},
		{"created_at", "", nil},
	},
	store.EventEpisode: {
		{"work_id", "所属作品", func(n namer, r row, col string) string { return n.work(r.id(col)) }},
		{"type", "类型", episodeType},
		{"ep_no", "集号", nil},
		{"sort", "", nil},
		{"title_override", "标题", nil},
		{"summary_override", "简介", nil},
		{"still_custom", "剧照", filled("自己换的", "默认")},
		{"bgm_ep_id", "bgm 章节", noZero},
	},
	store.EventFile: {
		{"work_id", "所属作品", func(n namer, r row, col string) string { return n.work(r.id(col)) }},
		{"episode_id", "绑到", func(n namer, r row, col string) string { return n.episode(r.id(col)) }},
		{"ep_confirmed", "", nil},
		{"role", "类型", words(map[string]string{store.RoleMain: "正片", store.RoleSP: "特别篇", store.RoleExtra: "附加内容", store.RoleSub: "字幕"})},
		{"trashed_at", "文件", filled("回收站", "媒体库")},
		{"trash_path", "", nil},
		{"path", "位置", nil},
		{"logical_name", "", nil},
		{"subgroup", "字幕组", nil},
		{"lang", "字幕语言", nil},
		{"resolution", "画质", nil},
		{"codec", "编码", nil},
		{"source", "片源", nil},
		{"infohash", "", nil},
		{"size_bytes", "大小", noZero},
		{"id", "", nil},
		{"added_at", "", nil},
	},
	store.EventTask: {
		{"status", "下载", func(_ namer, r row, col string) string { return taskStatus(r.text(col)) }},
		{"error", "失败原因", func(_ namer, r row, col string) string { return logx.RedactLinks(r.text(col)) }}, // 种子地址里常带个人密钥
		{"dismissed", "下载列表", yesNo("已移出", "显示")},
		{"downloader", "下载到", nil},
		{"save_path", "保存到", func(_ namer, r row, col string) string { return path.Base(r.text(col)) }},
		{"work_id", "所属作品", func(n namer, r row, col string) string { return n.work(r.id(col)) }},
		{"episode_id", "绑到", func(n namer, r row, col string) string { return n.episode(r.id(col)) }},
		{"release_id", "", nil},
		{"external_id", "", nil},
		{"is_collection", "", nil},
		{"id", "", nil},
		{"created_at", "", nil},
	},
	store.EventCollection: {
		{"status", "收藏", func(_ namer, r row, col string) string {
			if s := r.text(col); s != "" {
				return store.CollectionName(s)
			}
			return ""
		}},
		{"favorite", "最爱", yesNo("是", "否")},
		{"work_id", "", nil},
		{"user_id", "", nil},
	},
	store.EventProgress: {
		{"finished", "观看", yesNo("看完", "没看完")},
		{"work_id", "", nil},
		{"episode_id", "", nil},
	},
	store.EventMerge: {
		{"work_id", "并到", func(n namer, r row, col string) string { return n.work(r.id(col)) }},
		{"title", "并入的作品", nil},
		{"merged_at", "", nil},
		{"bgm_subject_id", "", nil},
	},
}

func taskStatus(s string) string {
	return cmp.Or(map[string]string{
		store.TaskWaiting: "等待中", store.TaskDownloading: "下载中", store.TaskPaused: "已暂停",
		store.TaskCompleted: "已完成", store.TaskFailed: "失败",
	}[s], s)
}

// clock 把秒写成 1:02:03。
func clock(sec float64) string {
	s := int(math.Round(sec))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
