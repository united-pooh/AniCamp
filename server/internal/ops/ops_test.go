package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/store"
)

type fixture struct {
	*Service
	wid, e1, e2 int64
	refreshed   []int64
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{Service: New(Deps{Store: st, Backups: backup.New(st.DB(), filepath.Join(dir, "backups"), "")})}
	f.refresh = func(id int64) { f.refreshed = append(f.refreshed, id) }
	f.wid = f.work(t, 1, "某番")
	for i, e := range []*int64{&f.e1, &f.e2} {
		n := float64(i + 1)
		*e, err = st.UpsertEpisode(&store.Episode{WorkID: f.wid, BgmEpID: int64(i + 1), Type: store.EpMain, Sort: n, EpNo: n, TitleOrig: "原題", Summary: "bgm 简介"})
		if err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fixture) work(t *testing.T, bgm int64, title string) int64 {
	t.Helper()
	id, err := f.st.UpsertWork(&store.Work{BgmSubjectID: bgm, TitleCN: title})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) title(t *testing.T, ep int64) string {
	t.Helper()
	e, err := f.st.GetEpisode(ep)
	if err != nil {
		t.Fatal(err)
	}
	return e.Title
}

func (f *fixture) calls(t *testing.T) []store.Call {
	t.Helper()
	cs, _, err := f.st.ListCalls(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func op(tool string) Op {
	return Op{Actor: Actor{UserID: 1, Username: "u", Source: "paw"}, Tool: tool, Reason: "补标题", Args: "{}"}
}

func str(s string) *string { return &s }

func epTitle(id int64, title string) Edit {
	return Edit{Kind: store.KindEpisode, ID: id, Title: str(title)}
}

func TestUpdateRecordsEveryChange(t *testing.T) {
	f := setup(t)
	res, err := f.UpdateMetadata(op("update_metadata"), []Edit{
		epTitle(f.e1, "出发"),
		{Kind: store.KindEpisode, ID: f.e2, Title: str("重逢"), Summary: str("新简介")},
		{Kind: store.KindWork, ID: f.wid, Title: str("某番")}, // 和现在一样
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 3 || res.Unchanged != 1 || f.title(t, f.e1) != "出发" || f.title(t, f.e2) != "重逢" {
		t.Fatalf("结果 = %+v", res)
	}
	cs := f.calls(t)
	if len(cs) != 1 || cs[0].ID != res.CallID || cs[0].Source != "paw" || cs[0].Reason != "补标题" || cs[0].Status != store.CallDone || len(cs[0].Changes) != 3 {
		t.Fatalf("记录 = %+v", cs)
	}
	c := cs[0].Changes[2]
	if c.Object != "某番 · 第 2 集" || c.Field != store.FieldSummary || c.Before != "bgm 简介" || c.After != "新简介" {
		t.Fatalf("第三项 = %+v", c)
	}
}

func TestPreviewWritesNothing(t *testing.T) {
	f := setup(t)
	o := op("update_metadata")
	o.Preview = true
	res, err := f.UpdateMetadata(o, []Edit{epTitle(f.e1, "出发")})
	if err != nil || len(res.Changes) != 1 || res.Changes[0].After != "出发" || res.CallID != 0 {
		t.Fatalf("预览 = %+v %v", res, err)
	}
	other := f.work(t, 2, "续集")
	if res, err = f.AssignSeries(o, []int64{f.wid, other}, SeriesTarget{NewName: "新系列"}); err != nil || len(res.Changes) != 2 {
		t.Fatalf("预览 = %+v %v", res, err)
	}
	if series, _ := f.st.ListSeries(); f.title(t, f.e1) != "" || len(f.calls(t)) != 0 || len(series) != 0 {
		t.Fatal("预览写了库")
	}
}

// 有一项不合法就整次不改，失败本身也留记录。
func TestOneBadItemRejectsAll(t *testing.T) {
	long := strings.Repeat("长", maxTitle+1)
	for name, bad := range map[string]Edit{
		"不存在的集":  epTitle(999, "x"),
		"不认识的对象": {Kind: "user", ID: 1, Title: str("x")},
		"太长":     epTitle(2, long),
		"标题带换行":  epTitle(2, "a\nb"),
		"像密钥":    epTitle(2, "token=abcdef123456"),
		"抹掉过的文字": epTitle(2, "basic ***"),
		"什么都没改":  {Kind: store.KindEpisode, ID: 2},
		"重复":     epTitle(1, "再来一次"),
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			edits := []Edit{epTitle(f.e1, "出发"), bad}
			if _, err := f.UpdateMetadata(op("update_metadata"), edits); err == nil {
				t.Fatal("应当报错")
			} else if strings.Contains(err.Error(), "abcdef123456") {
				t.Fatalf("报错里带出了密钥：%v", err)
			}
			if f.title(t, f.e1) != "" {
				t.Fatal("合法的那项也不该写进去")
			}
			cs := f.calls(t)
			if len(cs) != 1 || cs[0].Status != store.CallFailed || cs[0].Error == "" || len(cs[0].Changes) != 0 {
				t.Fatalf("失败记录 = %+v", cs)
			}
		})
	}
	f := setup(t)
	many := make([]Edit, MaxEdits+1)
	for i := range many {
		many[i] = epTitle(int64(i+1), fmt.Sprint(i))
	}
	if _, err := f.UpdateMetadata(op("update_metadata"), many); err == nil {
		t.Error("超过上限应当报错")
	}
	if _, err := f.UpdateMetadata(op("update_metadata"), nil); err == nil {
		t.Error("一项都没有应当报错")
	}
}

// 记录写不进去，修改也不生效。
func TestNoRecordNoChange(t *testing.T) {
	for _, table := range []string{"mcp_calls", "mcp_changes"} {
		f := setup(t)
		if _, err := f.st.DB().Exec(`DROP TABLE ` + table); err != nil {
			t.Fatal(err)
		}
		if _, err := f.UpdateMetadata(op("update_metadata"), []Edit{epTitle(f.e1, "出发")}); err == nil {
			t.Errorf("%s 写不进去应当报错", table)
		}
		if got := f.title(t, f.e1); got != "" {
			t.Errorf("%s 写不进去，标题却改成了 %q", table, got)
		}
	}
	f := setup(t)
	_, _ = f.st.DB().Exec(`DROP TABLE mcp_calls`)
	if _, _, err := f.Backup(op("backup")); err == nil {
		t.Error("记录写不进去，维护操作也不该执行")
	}
	if _, err := os.Stat(f.backups.Dir()); !os.IsNotExist(err) {
		t.Error("备份不该生成")
	}
}

func TestUndo(t *testing.T) {
	f := setup(t)
	first, err := f.UpdateMetadata(op("update_metadata"), []Edit{epTitle(f.e1, "出发"), epTitle(f.e2, "重逢")})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.Undo(op("undo_changes"), first.Changes[0].ID)
	if err != nil || len(res.Changes) != 1 || res.Changes[0].Before != "出发" || res.Changes[0].After != "" {
		t.Fatalf("撤销一项 = %+v %v", res, err)
	}
	if f.title(t, f.e1) != "" || f.title(t, f.e2) != "重逢" {
		t.Fatal("只该撤销第一项")
	}
	if _, err := f.Undo(op("undo_changes"), first.Changes[0].ID); err == nil {
		t.Error("不能撤销两次")
	}
	// 撤销整次：已经撤销过的跳过
	if res, err = f.UndoCall(op("undo_changes"), first.CallID); err != nil || len(res.Changes) != 1 || f.title(t, f.e2) != "" {
		t.Fatalf("撤销整次 = %+v %v", res, err)
	}
	if _, err := f.UndoCall(op("undo_changes"), first.CallID); err == nil {
		t.Error("整次都撤销过了应当报错")
	}
	// 撤销也是一条记录，可以再撤销回来
	if res, err = f.UndoCall(op("undo_changes"), res.CallID); err != nil || f.title(t, f.e2) != "重逢" {
		t.Fatalf("撤销「撤销」 = %+v %v", res, err)
	}
}

// 后来又改过的不覆盖。
func TestUndoConflict(t *testing.T) {
	f := setup(t)
	first, _ := f.UpdateMetadata(op("update_metadata"), []Edit{epTitle(f.e1, "出发"), epTitle(f.e2, "重逢")})
	if _, err := f.UpdateMetadata(op("update_metadata"), []Edit{epTitle(f.e1, "启程")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Undo(op("undo_changes"), first.Changes[0].ID); err == nil || !strings.Contains(err.Error(), "后来又改过") {
		t.Fatalf("应当提示冲突：%v", err)
	}
	res, err := f.UndoCall(op("undo_changes"), first.CallID)
	if err != nil || len(res.Changes) != 1 || len(res.Conflicts) != 1 || !strings.Contains(res.Conflicts[0], "第 1 集") {
		t.Fatalf("整次撤销应撤掉没冲突的、列出冲突的：%+v %v", res, err)
	}
	if f.title(t, f.e1) != "启程" || f.title(t, f.e2) != "" {
		t.Fatalf("标题 = %q %q", f.title(t, f.e1), f.title(t, f.e2))
	}
	// 作品删掉之后
	_ = f.st.DeleteWork(f.wid)
	if _, err := f.Undo(op("undo_changes"), first.Changes[0].ID); err == nil {
		t.Error("作品没了应当报错")
	}
}

func TestSetMikanAndUndo(t *testing.T) {
	f := setup(t)
	cands := []store.SourceCandidate{{MikanID: 11, Title: "某番 第一季"}, {MikanID: 12, Title: "某番 第二季"}}
	if err := f.st.SetWorkSource(f.wid, 0, "pending", cands, "请选一个"); err != nil {
		t.Fatal(err)
	}
	res, err := f.SetMikan(op("set_mikan"), f.wid, 12)
	if err != nil || len(res.Changes) != 1 || res.Changes[0].Before != "待确认" || res.Changes[0].After != "某番 第二季（12）" {
		t.Fatalf("确认蜜柑 = %+v %v", res, err)
	}
	if w, _ := f.st.GetWork(f.wid); w.MikanID != 12 || w.SourceState != "ok" {
		t.Fatalf("作品 = %d %q", w.MikanID, w.SourceState)
	}
	if len(f.refreshed) != 1 || f.refreshed[0] != f.wid {
		t.Errorf("确认后应拉一次发布：%v", f.refreshed)
	}
	if res, _ = f.SetMikan(op("set_mikan"), f.wid, 12); res.Unchanged != 1 || len(f.calls(t)) != 1 {
		t.Errorf("没变化不该留记录：%+v", res)
	}
	if _, err = f.UndoCall(op("undo_changes"), f.calls(t)[0].ID); err != nil {
		t.Fatal(err)
	}
	if w, _ := f.st.GetWork(f.wid); w.MikanID != 0 || w.SourceState != "pending" || len(w.SourceCandidates) != 2 || w.SourceError != "请选一个" {
		t.Fatalf("撤销后 = %+v", w)
	}
	if _, err := f.SetMikan(op("set_mikan"), 999, 1); err == nil {
		t.Error("不存在的作品应当报错")
	}
	if _, err := f.SetMikan(op("set_mikan"), f.wid, -1); err == nil {
		t.Error("负数 ID 应当报错")
	}
}

func TestAssignSeriesAndUndo(t *testing.T) {
	f := setup(t)
	b, c := f.work(t, 2, "第二季"), f.work(t, 3, "剧场版")
	old, _ := f.st.CreateSeries("旧系列")
	_ = f.st.AssignSeries(f.wid, old, 5)

	res, err := f.AssignSeries(op("assign_series"), []int64{f.wid, b}, SeriesTarget{NewName: "新系列"})
	if err != nil || len(res.Changes) != 2 || res.Changes[0].Before != "旧系列" || res.Changes[0].After != "新系列" {
		t.Fatalf("新建系列 = %+v %v", res, err)
	}
	w, _ := f.st.GetWork(f.wid)
	sid := w.SeriesID
	if sr, _ := f.st.GetSeries(sid); sr.Name != "新系列" || !sr.Locked {
		t.Fatalf("系列 = %+v", sr)
	}
	if _, err := f.st.GetSeries(old); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("空了的旧系列应当删掉")
	}

	// 加入已有系列，排在最后
	if _, err = f.AssignSeries(op("assign_series"), []int64{c}, SeriesTarget{ID: sid}); err != nil {
		t.Fatal(err)
	}
	if w, _ := f.st.GetWork(c); w.SeriesID != sid || w.SortOrder != 3 {
		t.Fatalf("剧场版 = 系列 %d 顺序 %d", w.SeriesID, w.SortOrder)
	}
	// 移出
	if _, err = f.AssignSeries(op("assign_series"), []int64{c}, SeriesTarget{Remove: true}); err != nil {
		t.Fatal(err)
	}
	if w, _ := f.st.GetWork(c); w.SeriesID != 0 {
		t.Fatal("没有移出")
	}

	// 撤销第一次：旧系列按原编号、原名重建
	if _, err = f.UndoCall(op("undo_changes"), res.CallID); err != nil {
		t.Fatal(err)
	}
	w, _ = f.st.GetWork(f.wid)
	if w.SeriesID != old || w.SeriesName != "旧系列" || w.SortOrder != 5 {
		t.Fatalf("撤销后 = %d %q %d", w.SeriesID, w.SeriesName, w.SortOrder)
	}
	if w, _ := f.st.GetWork(b); w.SeriesID != 0 {
		t.Fatal("第二季本来不在系列里")
	}

	for name, bad := range map[string]SeriesTarget{
		"什么都没说":  {},
		"两个都填":   {ID: old, NewName: "x"},
		"系列不存在":  {ID: 999},
		"同名系列已有": {NewName: "旧系列"},
	} {
		if _, err := f.AssignSeries(op("assign_series"), []int64{b}, bad); err == nil {
			t.Errorf("%s 应当报错", name)
		}
	}
	if _, err := f.AssignSeries(op("assign_series"), []int64{b, b}, SeriesTarget{ID: old}); err == nil {
		t.Error("重复的作品应当报错")
	}
}

func TestMaintenanceIsRecorded(t *testing.T) {
	f := setup(t)
	b, _, err := f.Backup(op("backup"))
	if err != nil || b.Size == 0 {
		t.Fatalf("备份 = %+v %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(f.backups.Dir(), b.Name)); err != nil {
		t.Fatal(err)
	}
	cs := f.calls(t)
	if len(cs) != 1 || cs[0].Status != store.CallDone || !strings.Contains(cs[0].Result, b.Name) {
		t.Fatalf("记录 = %+v", cs)
	}
	if _, err := f.UndoCall(op("undo_changes"), cs[0].ID); err == nil {
		t.Error("备份不能撤销")
	}
	if _, _, err := f.FillMetadata(context.Background(), op("fill_metadata"), 999); err == nil {
		t.Error("不存在的作品应当报错")
	}
}

// AI 改的、网页上撤销的，在改动记录里都分得清是谁。
func TestEditsAreSigned(t *testing.T) {
	f := setup(t)
	byAI := op("set_mikan")
	byAI.Title = "更换蜜柑番剧"
	res, err := f.SetMikan(byAI, f.wid, 3000)
	if err != nil {
		t.Fatal(err)
	}
	web := Op{Actor: Actor{UserID: 1, Username: "u", Source: FromWeb}, Tool: "undo_changes", Title: "撤销修改"}
	if _, err := f.UndoCall(web, res.CallID); err != nil {
		t.Fatal(err)
	}
	list, _, err := f.st.ListEvents(store.EventFilter{WorkID: f.wid, Limit: 2})
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	undo, set := list[0], list[1]
	if set.Via != store.ViaAI || set.Client != "paw" || set.Who != "u" || set.What != "更换蜜柑番剧" || set.After["mikan_id"] != 3000.0 {
		t.Errorf("AI 改的 = %+v", set)
	}
	if undo.Via != store.ViaWeb || undo.Client != "" || undo.What != "撤销修改" || undo.Before["mikan_id"] != 3000.0 || undo.Op == set.Op {
		t.Errorf("网页上撤销的 = %+v", undo)
	}
}

// 上次没跑完就停了服务：重启后不能一直显示进行中。
func TestUnfinishedCallsFailOnRestart(t *testing.T) {
	f := setup(t)
	if _, err := f.st.InsertCall(&store.Call{Username: "u", Source: "paw", Tool: "fill_metadata", Status: store.CallRunning}); err != nil {
		t.Fatal(err)
	}
	New(Deps{Store: f.st})
	if cs := f.calls(t); cs[0].Status != store.CallFailed || cs[0].Error == "" {
		t.Fatalf("记录 = %+v", cs)
	}
}

func TestRecordsAreRedacted(t *testing.T) {
	f := setup(t)
	o := op("update_metadata")
	o.Reason, o.Args = "token=abcdef123456", `{"reason":"token=abcdef123456"}`
	if _, err := f.UpdateMetadata(o, []Edit{epTitle(f.e1, "出发")}); err != nil {
		t.Fatal(err)
	}
	if c := f.calls(t)[0]; strings.Contains(c.Reason+c.Args, "abcdef123456") {
		t.Fatalf("记录里带了密钥：%+v", c)
	}
}

func TestChangeTextStaysOnOneLine(t *testing.T) {
	got := ChangeText(store.Change{Field: store.FieldSummary, Before: "第一段\n\n第二段", After: ""})
	if want := "简介 第一段 第二段 → 空"; got != want {
		t.Fatalf("got %q，want %q", got, want)
	}
}
