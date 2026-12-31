package history

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func open(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestReadsLikeWords(t *testing.T) {
	st := open(t)
	u, _ := st.CreateUser("主人", "secret1", true)
	w, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "某番"})
	e1, _ := st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	e2, _ := st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 2, Type: store.EpMain, Sort: 2, EpNo: 2})
	rel, _, _ := st.UpsertRelease(&store.Release{EpisodeID: e1, Infohash: "aa"})
	id, _ := st.InsertFile(&store.File{WorkID: w, EpisodeID: e1, Role: store.RoleMain, Path: "某番/01.mkv"})
	first, err := List(st, store.EventFilter{Viewer: u.ID, WorkID: w, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	last := first.Records[0].ID

	// do 做一件事，返回记下来的：「谁|在做什么|哪一集 哪一项 改前→改后」
	do := func(src store.Source, act func(st *store.Store) error) string {
		t.Helper()
		src.Op = store.NewOp()
		if err := act(st.For(store.WithSource(context.Background(), &src))); err != nil {
			t.Fatal(err)
		}
		page, err := List(st, store.EventFilter{Viewer: u.ID, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range page.Records {
			if r.ID <= last {
				continue
			}
			for _, c := range r.Changes {
				out = append(out, r.Who+"|"+r.What+"|"+strings.TrimSpace(c.Object+" "+c.Field)+" "+c.Before+"→"+c.After)
			}
		}
		if len(page.Records) > 0 {
			last = page.Records[0].ID
		}
		return strings.Join(out, "；")
	}
	web := store.Source{UserID: u.ID, Who: "主人", Via: store.ViaWeb}
	as := func(what string) store.Source { s := web; s.What = what; return s }
	ai := store.Source{UserID: u.ID, Who: "主人", Via: store.ViaAI, What: "更换蜜柑番剧"}
	auto := store.Source{Via: store.ViaAuto, What: "下载"}
	var task store.Task
	for _, x := range []struct {
		by   store.Source
		do   func(st *store.Store) error
		want string
	}{
		{as("改绑剧集"), func(st *store.Store) error { return st.UpdateFileBinding(id, e2, store.RoleMain, "x") }, "主人|改绑剧集|第 2 集 绑到 第 1 集→第 2 集"},
		{as("设置收藏状态"), func(st *store.Store) error { return st.SetCollectionStatus(u.ID, w, store.ColWish) }, "主人|设置收藏状态|收藏 →想看"},
		{as("设置收藏状态"), func(st *store.Store) error { return st.SetCollectionStatus(u.ID, w, store.ColDoing) }, "主人|设置收藏状态|收藏 想看→在看"},
		{as("标记片头片尾"), func(st *store.Store) error {
			return st.UpsertSkip(store.SkipSegment{FileID: id, Kind: "ed", StartSec: 1300, EndSec: 1390, Source: store.SkipManual})
		}, "主人|标记片头片尾|第 2 集 片尾 →21:40–23:10"},
		{as("标记片头片尾"), func(st *store.Store) error {
			return st.UpsertSkip(store.SkipSegment{FileID: id, Kind: "ed", StartSec: 1301, EndSec: 1390, Source: store.SkipManual})
		}, "主人|标记片头片尾|第 2 集 片尾 21:40–23:10→21:41–23:10"},
		{as("删除文件版本"), func(st *store.Store) error { return st.TrashFile(id, ".trash/1/01.mkv") }, "主人|删除文件版本|第 2 集 文件 媒体库→回收站"},
		{as("从回收站恢复"), func(st *store.Store) error { return st.UntrashFile(id) }, "主人|从回收站恢复|第 2 集 文件 回收站→媒体库"},
		{ai, func(st *store.Store) error { return st.SetWorkSource(w, 3000, "ok", nil, "") }, "AI 助手|更换蜜柑番剧|蜜柑番剧 →3000；AI 助手|更换蜜柑番剧|下载源 没有→已确认"},
		{auto, func(st *store.Store) (err error) {
			task = store.Task{WorkID: w, EpisodeID: e1, ReleaseID: rel, Downloader: "fake", Status: store.TaskWaiting}
			task.ID, err = st.InsertTask(&task)
			return err
		}, "后台|下载|第 1 集 下载 →等待中"},
		{auto, func(st *store.Store) error {
			task.Status, task.Error = store.TaskFailed, "取种子失败：https://x.test/a?passkey=very-private"
			return st.UpdateTaskState(&task)
		}, "后台|下载|第 1 集 下载 等待中→失败；后台|下载|第 1 集 失败原因 →取种子失败：https://x.test/…"},
		{store.Source{}, func(st *store.Store) error { return st.SetFinished(u.ID, w, e1, true) }, "没记下是谁||第 1 集 观看 →看完"},
		{as("清除观看进度"), func(st *store.Store) error { return st.ResetProgress(u.ID, w, e1) }, "主人|清除观看进度|第 1 集 观看 看完→已清除"},
		{as("删除下载任务"), func(st *store.Store) error { return st.DeleteTask(task.ID) }, "主人|删除下载任务|第 1 集 下载 失败→已删除"},
		{as("移出媒体库"), func(st *store.Store) error { return st.RemoveWork(w) }, "主人|移出媒体库|媒体库 已加入→已移出"},
	} {
		if got := do(x.by, x.do); got != x.want {
			t.Errorf("得到 %q\n应为 %q", got, x.want)
		}
	}
}

// 一次操作改了几样归在一起；翻页不重不漏。
func TestGroupsAndPages(t *testing.T) {
	st := open(t)
	w, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "某番"})
	for i := range 3 {
		src := &store.Source{Via: store.ViaWeb, Who: "u", What: "加入媒体库", Op: int64(i + 1)}
		if err := st.As(src).Batch(func(st *store.Store) error {
			for _, name := range []string{"a", "b"} {
				if _, err := st.InsertFile(&store.File{WorkID: w, Role: store.RoleMain, Path: strings.Repeat("x", i) + name}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := List(st, store.EventFilter{WorkID: w, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Records) != 4 || len(page.Records[0].Changes) != 2 || page.Records[0].Changes[0].After != "xxa" || page.Next != 0 {
		t.Fatalf("%+v", page)
	}
	var seen []string
	for before := int64(0); ; {
		page, err := List(st, store.EventFilter{WorkID: w, Limit: 2, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Records {
			for _, c := range slices.Backward(r.Changes) {
				seen = append(seen, c.After)
			}
		}
		if before = page.Next; before == 0 {
			break
		}
	}
	if got := strings.Join(seen, " "); got != "xxb xxa xb xa b a 某番" {
		t.Fatalf("翻页 = %s", got)
	}
}

// 给表加了列，要想好在记录里怎么叫；不用给人看的写成空。
func TestEveryColumnHasAName(t *testing.T) {
	st := open(t)
	skip := map[string][]string{ // 不会单独出现在改动里的
		store.EventWork:       {"updated_at", "synced_at", "releases_at", "episodes_at", "rating", "popularity", "source_error", "air_time", "summary", "tags", "source_candidates"},
		store.EventEpisode:    {"id", "title", "summary", "duration_sec", "air_date", "title_orig", "air_at", "still_url"},
		store.EventFile:       {"hash", "release_id", "task_id"},
		store.EventTask:       {"progress", "speed_bps", "downloaded_bytes", "total_bytes", "updated_at", "files_json"},
		store.EventCollection: {"updated_at"},
		store.EventProgress:   {"user_id", "file_id", "position_sec", "duration_sec", "updated_at"},
	}
	for kind, table := range map[string]string{
		store.EventWork: "works", store.EventEpisode: "episodes", store.EventFile: "all_files", store.EventTask: "tasks",
		store.EventCollection: "collections", store.EventProgress: "progress", store.EventMerge: "merged_works",
	} {
		rows, err := st.DB().Query(`SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var col string
			if err := rows.Scan(&col); err != nil {
				t.Fatal(err)
			}
			named := slices.ContainsFunc(fields[kind], func(f field) bool { return f.col == col })
			if named == slices.Contains(skip[kind], col) {
				t.Errorf("%s.%s：要在 fields 里写它叫什么", table, col)
			}
		}
		rows.Close()
	}
}
