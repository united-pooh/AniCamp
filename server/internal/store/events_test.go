package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type eventFixture struct {
	*Store
	user, work, ep, rel int64
	last                int64
}

func eventStore(t *testing.T) *eventFixture {
	t.Helper()
	f := &eventFixture{Store: openTemp(t)}
	u, err := f.CreateUser("主人", "secret1", true)
	if err != nil {
		t.Fatal(err)
	}
	f.user = u.ID
	f.work, _ = f.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "番"})
	f.ep, _ = f.UpsertEpisode(&Episode{WorkID: f.work, BgmEpID: 1, Type: EpMain, Sort: 1, EpNo: 1})
	f.rel, _, _ = f.UpsertRelease(&Release{EpisodeID: f.ep, Infohash: hashA, Origin: "mikan"})
	f.fresh(t)
	return f
}

// fresh 返回上次看过以后新记下的，按发生的先后。
func (f *eventFixture) fresh(t *testing.T) []Event {
	t.Helper()
	all, _, err := f.ListEvents(EventFilter{Viewer: f.user, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].ID > f.last {
			out = append(out, all[i])
		}
	}
	if len(out) > 0 {
		f.last = out[len(out)-1].ID
	}
	return out
}

func (f *eventFixture) one(t *testing.T, what string) Event {
	t.Helper()
	list := f.fresh(t)
	if len(list) != 1 {
		t.Fatalf("%s：应当正好记一条，记了 %+v", what, list)
	}
	return list[0]
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// 每次改动自动记下改前和改后，只写变了的；变得太频繁的不记。
func TestChangesAreRecorded(t *testing.T) {
	f := eventStore(t)

	id, err := f.InsertFile(&File{WorkID: f.work, EpisodeID: f.ep, ReleaseID: f.rel, Role: RoleMain, Path: "a.mkv", SizeBytes: 9})
	must(t, err)
	e := f.one(t, "入库")
	if e.Kind != EventFile || e.Action != EventAdd || e.ObjectID != id || e.WorkID != f.work || e.EpisodeID != f.ep ||
		e.After["path"] != "a.mkv" || len(e.Before) != 0 || e.At == "" {
		t.Fatalf("入库 %+v", e)
	}
	if _, ok := e.After["trash_path"]; ok {
		t.Fatalf("空的不用写：%+v", e.After)
	}

	must(t, f.RelocateFile(id, "b.mkv"))
	e = f.one(t, "换位置")
	if e.Action != EventEdit || !reflect.DeepEqual(e.Before, map[string]any{"path": "a.mkv"}) || !reflect.DeepEqual(e.After, map[string]any{"path": "b.mkv"}) {
		t.Fatalf("换位置 %+v", e)
	}
	must(t, f.RelocateFile(id, "b.mkv"))
	if list := f.fresh(t); len(list) != 0 {
		t.Fatalf("没变就不记：%+v", list)
	}

	must(t, f.SetCollectionStatus(f.user, f.work, ColDoing))
	if e = f.one(t, "收藏"); e.Kind != EventCollection || e.WorkID != f.work || e.After["status"] != ColDoing {
		t.Fatalf("收藏 %+v", e)
	}

	must(t, f.UpsertSkip(SkipSegment{FileID: id, Kind: "op", StartSec: 1, EndSec: 90, Source: SkipManual}))
	if e = f.one(t, "手动标片头"); e.Kind != EventSkip || e.ObjectID != id || e.WorkID != f.work || e.EpisodeID != f.ep || e.After["end_sec"] != 90.0 {
		t.Fatalf("手动标片头 %+v", e)
	}
	must(t, f.UpsertSkip(SkipSegment{FileID: id, Kind: "ed", StartSec: 1, EndSec: 90, Source: SkipAniSkip}))
	if list := f.fresh(t); len(list) != 0 {
		t.Fatalf("自动查到的随时能重取，不记：%+v", list)
	}

	p := Progress{UserID: f.user, WorkID: f.work, EpisodeID: f.ep, FileID: id, PositionSec: 5, DurationSec: 100}
	must(t, f.UpsertProgress(&p))
	p.PositionSec = 50
	must(t, f.UpsertProgress(&p))
	if list := f.fresh(t); len(list) != 0 {
		t.Fatalf("播放位置不记：%+v", list)
	}
	must(t, f.SetFinished(f.user, f.work, f.ep, true))
	if e = f.one(t, "看完"); e.Kind != EventProgress || e.EpisodeID != f.ep || e.After["finished"] != 1.0 {
		t.Fatalf("看完 %+v", e)
	}
	must(t, f.ResetProgress(f.user, f.work, f.ep))
	if e = f.one(t, "清进度"); e.Action != EventRemove || e.Before["position_sec"] == nil {
		t.Fatalf("清掉的进度要留下看到哪 %+v", e)
	}

	task := &Task{WorkID: f.work, EpisodeID: f.ep, ReleaseID: f.rel, Downloader: "fake", Status: TaskWaiting}
	task.ID, err = f.InsertTask(task)
	must(t, err)
	f.one(t, "下载")
	task.Progress, task.SpeedBps = 0.5, 100
	must(t, f.UpdateTaskState(task))
	if list := f.fresh(t); len(list) != 0 {
		t.Fatalf("下载百分比不记：%+v", list)
	}
	task.Status = TaskCompleted
	must(t, f.UpdateTaskState(task))
	if e = f.one(t, "下完"); e.Kind != EventTask || e.Before["status"] != TaskWaiting || e.After["status"] != TaskCompleted {
		t.Fatalf("下完 %+v", e)
	}

	must(t, f.TrashFile(id, "x"))
	if e = f.one(t, "进回收站"); e.Kind != EventFile || e.After["trash_path"] != "x" {
		t.Fatalf("进回收站 %+v", e)
	}
	must(t, f.DropTrash(id)) // 片头标记是跟着视频一起没的，也要记
	list := f.fresh(t)
	kinds := map[string]Event{}
	for _, e := range list {
		kinds[e.Kind] = e
	}
	if len(list) != 2 || kinds[EventFile].Before["path"] != "b.mkv" || kinds[EventSkip].Before["end_sec"] != 90.0 || kinds[EventSkip].WorkID != f.work {
		t.Fatalf("清空回收站 %+v", list)
	}

	group := "某组"
	must(t, f.UpdateWorkPrefs(f.work, WorkPrefs{SubgroupPref: &group}))
	if e = f.one(t, "番的设置"); e.Kind != EventWork || e.After["subgroup_pref"] != "某组" {
		t.Fatalf("番的设置 %+v", e)
	}
	must(t, f.TouchReleases(f.work, ""))
	if list := f.fresh(t); len(list) != 0 {
		t.Fatalf("只是查了一次更新，不记：%+v", list)
	}
}

// 记得是谁、做什么时改的；没说是谁的不会张冠李戴。
func TestEventsKnowWho(t *testing.T) {
	f := eventStore(t)
	src := &Source{UserID: f.user, Who: "主人", Via: ViaWeb, What: "设置收藏状态", Op: 42}
	ctx := WithSource(context.Background(), src)
	st := f.For(ctx)

	must(t, st.SetCollectionStatus(f.user, f.work, ColDoing))
	if e := f.one(t, "单条"); e.Who != "主人" || e.Via != ViaWeb || e.What != "设置收藏状态" || e.Op != 42 || e.UserID != f.user {
		t.Fatalf("单条 %+v", e)
	}
	src.What = "取消收藏" // 同一个接口做两件事时，名字会改
	must(t, st.Batch(func(tx *Store) error {
		if err := tx.SetFavorite(f.user, f.work, true); err != nil {
			return err
		}
		return tx.SetCollectionStatus(f.user, f.work, "")
	}))
	list := f.fresh(t)
	if len(list) != 2 || list[0].What != "取消收藏" || list[1].Who != "主人" {
		t.Fatalf("一批 %+v", list)
	}
	must(t, f.SetCollectionStatus(f.user, f.work, ColDoing))
	if e := f.one(t, "没说是谁"); e.Who != "" || e.Via != "" {
		t.Fatalf("没说是谁 %+v", e)
	}

	boom := errors.New("半路失败")
	if err := st.Batch(func(tx *Store) error {
		_ = tx.SetCollectionStatus(f.user, f.work, ColCollect)
		return boom
	}); err != boom {
		t.Fatal(err)
	}
	if list := f.fresh(t); len(list) != 0 {
		t.Fatalf("改动没生效，记录也不能留：%+v", list)
	}
	if res := f.For(context.Background()); res != f.Store {
		t.Fatal("没带来源时就是原来的")
	}
	if id, err := st.InsertFile(&File{WorkID: f.work, Path: "a.mkv", Role: RoleMain}); err != nil {
		t.Fatal(err)
	} else if got, err := f.GetFile(id); err != nil || got.Path != "a.mkv" {
		t.Fatalf("记了记录以后，新文件的编号要还是对的：%d %v", id, err)
	}
}

// 别的用户的收藏和进度看不到；合并以后，原来那部的记录跟着走。
func TestListEvents(t *testing.T) {
	f := eventStore(t)
	other, _ := f.CreateUser("别人", "secret1", false)
	must(t, f.SetCollectionStatus(other.ID, f.work, ColDoing))
	if list := f.fresh(t); len(list) != 0 {
		t.Fatalf("别人的收藏：%+v", list)
	}
	into, _ := f.UpsertWork(&Work{BgmSubjectID: 2, TitleCN: "另一部"})
	id, _ := f.InsertFile(&File{WorkID: f.work, EpisodeID: f.ep, Path: "a.mkv", Role: RoleMain})
	must(t, f.MergeWorks(f.work, into))
	list, more, err := f.ListEvents(EventFilter{Viewer: f.user, WorkID: into, Limit: 1000})
	must(t, err)
	var added bool
	for _, e := range list {
		added = added || e.Kind == EventFile && e.Action == EventAdd && e.ObjectID == id
	}
	if !added || more {
		t.Fatalf("合并前的入库记录应当跟到新的这部：%+v", list)
	}
	page, more, err := f.ListEvents(EventFilter{Viewer: f.user, WorkID: into, Limit: 1})
	must(t, err)
	if len(page) != 1 || !more || page[0].ID != list[0].ID {
		t.Fatalf("第一页 %+v more=%v", page, more)
	}
	next, _, err := f.ListEvents(EventFilter{Viewer: f.user, WorkID: into, Before: page[0].ID, Limit: 1})
	must(t, err)
	if len(next) != 1 || next[0].ID != list[1].ID {
		t.Fatalf("第二页 %+v", next)
	}
	byEp, _, err := f.ListEvents(EventFilter{Viewer: f.user, WorkID: into, EpisodeID: f.ep, Limit: 100})
	must(t, err)
	for _, e := range byEp {
		if e.EpisodeID != f.ep {
			t.Fatalf("只看这一集 %+v", e)
		}
	}
	ep2, _ := f.UpsertEpisode(&Episode{WorkID: into, BgmEpID: 2, Type: EpMain, Sort: 2, EpNo: 2})
	must(t, f.UpdateFileBinding(id, ep2, RoleMain, "x"))
	if moved, _, _ := f.ListEvents(EventFilter{Viewer: f.user, WorkID: into, EpisodeID: f.ep, Limit: 1}); len(moved) != 1 || moved[0].EpisodeID != ep2 {
		t.Fatalf("视频改绑到别的集，原来那一集也要查得到：%+v", moved)
	}
	if len(byEp) == 0 || len(byEp) >= len(list) {
		t.Fatalf("只看这一集 %d 条，全部 %d 条", len(byEp), len(list))
	}
}

func TestPruneEvents(t *testing.T) {
	f := eventStore(t)
	must(t, f.SetCollectionStatus(f.user, f.work, ColDoing))
	must(t, f.SetFavorite(f.user, f.work, true))
	list := f.fresh(t)
	if _, err := f.db.Exec(`UPDATE events SET at = '2020-01-01T00:00:00Z' WHERE id = ?`, list[0].ID); err != nil {
		t.Fatal(err)
	}
	n, err := f.PruneEvents(time.Now().AddDate(0, 0, -1))
	must(t, err)
	if n != 1 {
		t.Fatalf("清了 %d 条", n)
	}
}

// 以后给表加了列，记录里自动会有，不用谁记得去改。
func TestNewColumnsAreRecorded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := Open(path)
	must(t, err)
	if _, err := st.db.Exec(`ALTER TABLE all_files ADD COLUMN brand_new TEXT NOT NULL DEFAULT ''`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "番"})
	id, _ := st.InsertFile(&File{WorkID: w, Path: "a.mkv", Role: RoleMain})
	if _, err := st.db.Exec(`UPDATE all_files SET brand_new = '有' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	list, _, err := st.ListEvents(EventFilter{Limit: 1})
	must(t, err)
	if len(list) != 1 || list[0].After["brand_new"] != "有" {
		t.Fatalf("%+v", list)
	}
	if f, err := st.GetFile(id); err != nil || f.Path != "a.mkv" {
		t.Fatalf("%+v %v", f, err)
	}
}

// 新加的表要么记，要么写明为什么不记。
func TestEveryTableIsRecordedOrNot(t *testing.T) {
	st := openTemp(t)
	rows, err := st.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	must(t, err)
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var name string
		must(t, rows.Scan(&name))
		seen[name] = true
		recorded := false
		for _, et := range eventTables {
			recorded = recorded || et.table == name
		}
		if _, off := notRecorded[name]; recorded == off {
			t.Errorf("表 %s：要么加进 eventTables，要么在 notRecorded 里写明为什么不记", name)
		}
	}
	for name := range notRecorded {
		if !seen[name] {
			t.Errorf("notRecorded 里的 %s 已经没有了", name)
		}
	}
}

// 升级搬数据不算用户的改动；记录里不会有密码和密钥。
func TestUpgradeAndSecretsAreNotRecorded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	openAt(t, path, 9, func(st *Store) {
		if _, err := st.db.Exec(`INSERT INTO works (id, title_cn, created_at, updated_at) VALUES (1, '甲', '', '')`); err != nil {
			t.Fatal(err)
		}
	})
	st, err := Open(path)
	must(t, err)
	defer st.Close()
	must(t, st.SetSetting("bgmToken", "tok-very-private"))
	if _, err := st.CreateUser("u", "pw-very-private", true); err != nil {
		t.Fatal(err)
	}
	st.Close()
	all := migrations
	migrations = append(all[:len(all):len(all)], []string{ // 以后的升级，那时触发器已经在了
		`UPDATE works SET subgroup_pref = '搬数据'`,
		`ALTER TABLE works DROP COLUMN studio`,
	})
	defer func() { migrations = all }()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	list, _, err := st.ListEvents(EventFilter{Limit: 100})
	must(t, err)
	raw, _ := json.Marshal(list)
	if len(list) != 0 || strings.Contains(string(raw), "private") {
		t.Fatalf("%s", raw)
	}
}
