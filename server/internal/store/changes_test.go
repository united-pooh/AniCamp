package store

import (
	"testing"
)

func seedWork(t *testing.T, st *Store) (wid, eid int64) {
	t.Helper()
	wid, err := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "bgm 作品名", Summary: "bgm 简介"})
	if err != nil {
		t.Fatal(err)
	}
	eid, err = st.UpsertEpisode(&Episode{WorkID: wid, BgmEpID: 7, Type: EpMain, Sort: 1, EpNo: 1, TitleOrig: "原題"})
	if err != nil {
		t.Fatal(err)
	}
	return wid, eid
}

// 手动或 AI 改过的标题、简介：再同步多少次都还在，清空后回到 bgm 的内容。
func TestOverridesSurviveSync(t *testing.T) {
	st := openTemp(t)
	wid, eid := seedWork(t, st)
	for _, o := range []struct {
		kind, field, value string
		id                 int64
	}{
		{KindWork, FieldTitle, "我的作品名", wid},
		{KindWork, FieldSummary, "我的简介", wid},
		{KindEpisode, FieldTitle, "出发", eid},
		{KindEpisode, FieldSummary, "单集简介", eid},
	} {
		if err := st.SetOverride(o.kind, o.id, o.field, o.value); err != nil {
			t.Fatal(err)
		}
		if got, err := st.GetOverride(o.kind, o.id, o.field); err != nil || got != o.value {
			t.Fatalf("%s.%s = %q %v", o.kind, o.field, got, err)
		}
	}

	sync := func() {
		_, _ = st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "bgm 新名", Summary: "bgm 新简介"})
		_, _ = st.UpsertEpisode(&Episode{WorkID: wid, BgmEpID: 7, Type: EpMain, Sort: 1, EpNo: 1, Title: "bgm 标题", Summary: "bgm 单集简介", TitleOrig: "原題"})
	}
	sync()
	w, _ := st.GetWork(wid)
	e, _ := st.GetEpisode(eid)
	if w.TitleCN != "我的作品名" || w.Summary != "我的简介" || e.Title != "出发" || e.Summary != "单集简介" {
		t.Fatalf("同步冲掉了改过的内容：%q %q %q %q", w.TitleCN, w.Summary, e.Title, e.Summary)
	}
	if list, _ := st.ListEpisodes(wid); len(list) != 1 || list[0].Title != "出发" {
		t.Fatalf("列表里的标题不一致：%+v", list)
	}

	_ = st.SetOverride(KindWork, wid, FieldSummary, "")
	_ = st.SetOverride(KindEpisode, eid, FieldTitle, "")
	w, _ = st.GetWork(wid)
	e, _ = st.GetEpisode(eid)
	if w.Summary != "bgm 新简介" || e.Title != "bgm 标题" {
		t.Fatalf("清空后应回到 bgm 的内容：%q %q", w.Summary, e.Title)
	}
}

func TestSetOverrideRejectsUnknownTarget(t *testing.T) {
	st := openTemp(t)
	wid, _ := seedWork(t, st)
	if err := st.SetOverride(KindWork, wid, "rating", "9"); err == nil {
		t.Error("没列出的字段应当报错")
	}
	if err := st.SetOverride("users", 1, FieldTitle, "x"); err == nil {
		t.Error("没列出的对象应当报错")
	}
	if err := st.SetOverride(KindEpisode, 999, FieldTitle, "x"); err != ErrNotFound {
		t.Errorf("不存在的集：%v", err)
	}
}

// 任务列表和继续观看直接读标题，也要用改过的。
func TestJoinedTitlesUseOverrides(t *testing.T) {
	st := openTemp(t)
	wid, eid := seedWork(t, st)
	u, err := st.CreateUser("u", "secret1", true)
	if err != nil {
		t.Fatal(err)
	}
	rid, _, err := st.UpsertRelease(&Release{EpisodeID: eid, Subgroup: "组", Title: "种子", Infohash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertTask(&Task{WorkID: wid, EpisodeID: eid, ReleaseID: rid, Downloader: "fake", Status: TaskWaiting}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO progress (user_id, work_id, episode_id, position_sec, duration_sec, updated_at) VALUES (?,?,?,30,100,?)`, u.ID, wid, eid, now()); err != nil {
		t.Fatal(err)
	}
	_ = st.SetOverride(KindWork, wid, FieldTitle, "我的作品名")
	_ = st.SetOverride(KindEpisode, eid, FieldTitle, "出发")

	tasks, _ := st.ListTasks("")
	if len(tasks) != 1 || tasks[0].WorkTitle != "我的作品名" || tasks[0].EpisodeTitle != "出发" {
		t.Errorf("任务列表 = %+v", tasks)
	}
	if _, err := st.DB().Exec(`UPDATE works SET cover_url = 'https://x/a.jpg', cover_custom = 7 WHERE id = ?`, wid); err != nil {
		t.Fatal(err)
	}
	if tasks, _ = st.ListTasks(""); tasks[0].CoverURL != "https://x/a.jpg" || tasks[0].CoverCustom != 7 {
		t.Errorf("任务的海报 = %q %d", tasks[0].CoverURL, tasks[0].CoverCustom)
	}
	cont, _ := st.ContinueWatching(u.ID, 5)
	if len(cont) != 1 || cont[0].WorkTitle != "我的作品名" || cont[0].EpisodeTitle != "出发" {
		t.Errorf("继续观看 = %+v", cont)
	}
}

func TestCallsAndChangesRoundTrip(t *testing.T) {
	st := openTemp(t)
	wid, _ := seedWork(t, st)
	var ids []int64
	for _, tool := range []string{"update_metadata", "backup"} {
		id, err := st.InsertCall(&Call{UserID: 1, Username: "u", Source: "paw", Reason: "补标题", Tool: tool, Args: `{"a":1}`, Status: CallRunning})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	cid, err := st.InsertChange(&Change{CallID: ids[0], Kind: KindWork, ObjectID: wid, Object: "bgm 作品名", Field: FieldTitle,
		Before: "", After: "新名", Restore: `""`, Applied: `"新名"`})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCall(ids[0], CallDone, "改了 1 项", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCall(ids[1], CallFailed, "", "磁盘满了"); err != nil {
		t.Fatal(err)
	}

	calls, more, err := st.ListCalls(0, 1)
	if err != nil || len(calls) != 1 || !more || calls[0].Tool != "backup" || calls[0].Status != CallFailed || calls[0].Error != "磁盘满了" {
		t.Fatalf("第一页 = %+v more=%v err=%v", calls, more, err)
	}
	calls, more, err = st.ListCalls(calls[0].ID, 10)
	if err != nil || len(calls) != 1 || more || len(calls[0].Changes) != 1 || calls[0].Changes[0].After != "新名" || calls[0].Result != "改了 1 项" {
		t.Fatalf("第二页 = %+v more=%v err=%v", calls, more, err)
	}

	if err := st.MarkUndone(cid, "u"); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkUndone(cid, "u"); err != ErrNotFound {
		t.Errorf("撤销过的不能再撤销：%v", err)
	}
	// 作品删了，记录还在
	if err := st.DeleteWork(wid); err != nil {
		t.Fatal(err)
	}
	c, err := st.GetChange(cid)
	if err != nil || c.Object != "bgm 作品名" || c.UndoneBy != "u" || c.UndoneAt == "" {
		t.Fatalf("记录 = %+v %v", c, err)
	}
}

func TestMCPTokens(t *testing.T) {
	st := openTemp(t)
	u, _ := st.CreateUser("u", "secret1", true)
	plain, tk, err := st.CreateMCPToken(u.ID, "paw", true)
	if err != nil || len(plain) < 40 || tk.Tail != plain[len(plain)-4:] {
		t.Fatalf("令牌 = %+v %v", tk, err)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM mcp_tokens WHERE hash = ? OR name = ?`, plain, plain).Scan(&n); err != nil || n != 0 {
		t.Fatalf("库里不能存令牌原文：%d %v", n, err)
	}
	got, err := st.MCPTokenByPlain(plain)
	if err != nil || got.ID != tk.ID || !got.CanWrite || got.UserID != u.ID || got.Name != "paw" {
		t.Fatalf("查令牌 = %+v %v", got, err)
	}
	if list, _ := st.ListMCPTokens(); len(list) != 1 || list[0].LastUsedAt == "" {
		t.Fatalf("应记下上次使用时间：%+v", list)
	}
	if _, err := st.MCPTokenByPlain(plain + "x"); err != ErrNotFound {
		t.Errorf("错的令牌：%v", err)
	}
	if err := st.DeleteMCPToken(tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MCPTokenByPlain(plain); err != ErrNotFound {
		t.Errorf("停用后还能用：%v", err)
	}
	if err := st.DeleteMCPToken(tk.ID); err != ErrNotFound {
		t.Errorf("停用不存在的令牌：%v", err)
	}
}
