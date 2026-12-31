package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/history"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func (e *env) lastEvent(t *testing.T) int64 {
	t.Helper()
	var id int64
	if err := e.st.DB().QueryRow(`SELECT COALESCE(MAX(id), 0) FROM events`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// eventsAfter 是编号比 last 大的记录，按发生的先后。
func (e *env) eventsAfter(t *testing.T, last int64) []store.Event {
	t.Helper()
	list, _, err := e.st.ListEvents(store.EventFilter{Viewer: 1, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].ID > last {
			out = append(out, list[i])
		}
	}
	return out
}

// 主要的写操作走一遍：都要留下记录，写着谁、在做什么（每次请求都查，见 env.do）。
func TestWritesLeaveSignedEvents(t *testing.T) {
	e := newEnv(t)
	root, _ := e.st.ArchiveRoot()
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "某番"})
	other, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 501, TitleCN: "另一部"})
	for _, id := range []int64{w, other} {
		_ = e.st.TouchReleases(id, "") // 刚查过，不再去蜜柑
	}
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1})
	ep2, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 9002, Type: store.EpMain, Sort: 2, EpNo: 2})
	rel, _, _ := e.st.UpsertRelease(&store.Release{EpisodeID: ep, Infohash: "aa", Subgroup: "某组", Magnet: "magnet:?xt=urn:btih:aa"})
	file := func(name string) int64 {
		if err := os.WriteFile(filepath.Join(root, name), []byte("视频"+name), 0o644); err != nil {
			t.Fatal(err)
		}
		id, err := e.st.InsertFile(&store.File{WorkID: w, EpisodeID: ep, Role: store.RoleMain, Path: name, SizeBytes: int64(len("视频" + name))})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a := file("a.mkv")
	file("b.mkv")
	do := func(method, path, body, what, kind, action string) store.Event {
		t.Helper()
		last := e.lastEvent(t)
		if resp, raw := e.do(t, method, "/api/v1/"+path, strings.NewReader(body), "application/json"); resp.StatusCode >= 300 {
			t.Fatalf("%s %s = %d %s", method, path, resp.StatusCode, raw)
		}
		for _, ev := range e.eventsAfter(t, last) {
			if ev.What == what && ev.Kind == kind && ev.Action == action && ev.Who == "u" && ev.Via == store.ViaWeb {
				return ev
			}
		}
		t.Fatalf("%s %s：没有「%s」的 %s %s 记录：%+v", method, path, what, kind, action, e.eventsAfter(t, last))
		return store.Event{}
	}
	work := fmt.Sprintf("works/%d", w)

	do("PUT", work+"/collection", `{"status":"wish"}`, "设置收藏状态", store.EventCollection, store.EventAdd)
	do("PUT", work+"/favorite", `{"favorite":true}`, "设为最爱", store.EventCollection, store.EventEdit)
	do("PUT", work+"/favorite", `{"favorite":false}`, "取消最爱", store.EventCollection, store.EventEdit)
	do("PUT", work+"/prefs", `{"subgroupPref":"某组"}`, "修改作品设置", store.EventWork, store.EventEdit)
	do("POST", "progress", fmt.Sprintf(`{"workId":%d,"episodeId":%d,"positionSec":98,"durationSec":100,"finished":true}`, w, ep), "播放", store.EventProgress, store.EventAdd)
	do("POST", "progress/mark", fmt.Sprintf(`{"workId":%d,"episodeId":%d,"finished":false}`, w, ep), "标记为未看", store.EventProgress, store.EventEdit)
	do("POST", "progress/reset", fmt.Sprintf(`{"workId":%d,"episodeId":%d}`, w, ep), "清除观看进度", store.EventProgress, store.EventRemove)
	do("POST", fmt.Sprintf("files/%d/skips", a), `{"kind":"op","startSec":1,"endSec":91}`, "标记片头片尾", store.EventSkip, store.EventAdd)
	do("DELETE", fmt.Sprintf("files/%d/skips/op", a), "", "删除片头片尾标记", store.EventSkip, store.EventRemove)

	ev := do("PUT", fmt.Sprintf("files/%d", a), fmt.Sprintf(`{"episodeId":%d}`, ep2), "改绑剧集", store.EventFile, store.EventEdit)
	if ev.Before["episode_id"] != float64(ep) || ev.After["episode_id"] != float64(ep2) {
		t.Errorf("改绑要看得出从哪一集到哪一集：%+v", ev)
	}
	do("DELETE", fmt.Sprintf("files/%d?deleteFile=true", a), "", "删除文件版本", store.EventFile, store.EventEdit)
	do("POST", "trash/restore", fmt.Sprintf(`{"ids":[%d]}`, a), "从回收站恢复", store.EventFile, store.EventEdit)
	do("DELETE", fmt.Sprintf("files/%d", a), "", "删除文件版本", store.EventFile, store.EventRemove)
	do("POST", "library/adopt", fmt.Sprintf(`{"items":[{"path":"a.mkv","workId":%d,"episodeId":%d}]}`, w, ep), "加入媒体库", store.EventFile, store.EventAdd)
	if _, err := library.Backfill(e.st); err != nil { // 有校验值才认得出是换了位置
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "b.mkv"), filepath.Join(root, "b2.mkv")); err != nil {
		t.Fatal(err)
	}
	do("POST", "library/verify", "", "检查文件", store.EventFile, store.EventEdit)

	do("POST", "tasks", fmt.Sprintf(`{"workId":%d,"episodeId":%d,"releaseId":%d}`, w, ep, rel), "下载", store.EventTask, store.EventAdd)
	tasks, _ := e.st.ListTasks("")
	do("POST", fmt.Sprintf("tasks/%d/pause", tasks[0].ID), "", "暂停下载", store.EventTask, store.EventEdit)
	do("POST", fmt.Sprintf("tasks/%d/resume", tasks[0].ID), "", "继续下载", store.EventTask, store.EventEdit)
	do("DELETE", fmt.Sprintf("tasks/%d", tasks[0].ID), "", "删除下载任务", store.EventTask, store.EventRemove)

	do("POST", "series", fmt.Sprintf(`{"name":"某系列","workIds":[%d,%d]}`, w, other), "新建系列", store.EventWork, store.EventEdit)
	do("DELETE", work, "", "移出媒体库", store.EventWork, store.EventEdit)
	do("POST", work+"/restore", "", "重新加入媒体库", store.EventWork, store.EventEdit)
	do("DELETE", work+"?files=true", "", "移出媒体库", store.EventFile, store.EventEdit)
	do("DELETE", "trash", "", "清空回收站", store.EventFile, store.EventRemove)
	do("POST", work+"/merge", fmt.Sprintf(`{"into":%d}`, other), "合并作品", store.EventWork, store.EventRemove)
	do("DELETE", fmt.Sprintf("works/%d/merged/500", other), "", "拆开合并的作品", store.EventMerge, store.EventRemove)
}

// 作品页的「改动记录」：能按集看；别的用户的收藏和进度看不到。
func TestWorkHistory(t *testing.T) {
	e := newEnv(t)
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "某番"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1})
	other, _ := e.st.CreateUser("别人", "secret1", false)
	_ = e.st.SetCollectionStatus(other.ID, w, store.ColDropped)
	e.json(t, "PUT", fmt.Sprintf("/api/v1/works/%d/collection", w), `{"status":"wish"}`, 200, nil)
	e.json(t, "POST", "/api/v1/progress/mark", fmt.Sprintf(`{"workId":%d,"episodeId":%d,"finished":true}`, w, ep), 200, nil)

	var page history.Page
	e.json(t, "GET", fmt.Sprintf("/api/v1/works/%d/history", w), "", 200, &page)
	var got []string
	for _, r := range page.Records {
		for _, c := range r.Changes {
			got = append(got, r.Who+" "+r.What+"："+c.Object+c.Field+" "+c.Before+"→"+c.After)
		}
	}
	want := "u 标记为已看：第 1 集观看 →看完；u 设置收藏状态：收藏 →想看；没记下是谁 ：作品 →某番"
	if strings.Join(got, "；") != want || page.Next != 0 {
		t.Fatalf("得到 %q\n应为 %q", got, want)
	}
	e.json(t, "GET", fmt.Sprintf("/api/v1/works/%d/history?episode=%d", w, ep), "", 200, &page)
	if len(page.Records) != 1 || page.Records[0].What != "标记为已看" {
		t.Fatalf("只看这一集 = %+v", page.Records)
	}
}
