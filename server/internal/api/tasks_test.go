package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// 批量下发一次请求建好全部任务；其中一条有问题不影响其他的。
func TestCreateTasksBatch(t *testing.T) {
	e := newEnv(t)
	workID, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "长篇番"})
	var items []string
	for i := 1; i <= 3; i++ {
		ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: int64(i), Type: store.EpMain, Sort: float64(i), EpNo: float64(i)})
		rel, _, _ := e.st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "A", Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%d", i), Infohash: fmt.Sprint(i)})
		if i == 3 {
			rel = 999
		}
		items = append(items, fmt.Sprintf(`{"episodeId":%d,"releaseId":%d}`, ep, rel))
	}
	body := fmt.Sprintf(`{"workId":%d,"items":[%s]}`, workID, strings.Join(items, ","))
	resp, raw := e.do(t, "POST", "/api/v1/tasks/batch", strings.NewReader(body), "application/json")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d %s", resp.StatusCode, raw)
	}
	var got struct {
		Created int    `json:"created"`
		Failed  int    `json:"failed"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Created != 2 || got.Failed != 1 || got.Error == "" {
		t.Fatalf("got %+v", got)
	}
	if list, _ := e.st.ListTasks(""); len(list) != 2 {
		t.Fatalf("任务数 = %d, want 2", len(list))
	}
	if resp, _ := e.do(t, "POST", "/api/v1/tasks/batch", strings.NewReader(`{"workId":1,"items":[]}`), "application/json"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("空列表 status = %d, want 400", resp.StatusCode)
	}
}

// seedTasks 直接在库里放好几个任务，状态按参数来；completed 的带一个入库文件。
func (e *env) seedTasks(t *testing.T, statuses ...string) (workID int64, ids []int64) {
	t.Helper()
	workID, _ = e.st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "长篇番"})
	for i, status := range statuses {
		n := i + 1
		ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: int64(n), Type: store.EpMain, Sort: float64(n), EpNo: float64(n)})
		rel, _, _ := e.st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "A", Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%d", n), Infohash: fmt.Sprint(n)})
		id, err := e.st.InsertTask(&store.Task{WorkID: workID, EpisodeID: ep, ReleaseID: rel, Downloader: "fake", SavePath: t.TempDir(), Status: status})
		if err != nil {
			t.Fatal(err)
		}
		if status == "completed" {
			if _, err := e.st.InsertFile(&store.File{WorkID: workID, EpisodeID: ep, ReleaseID: rel, Role: store.RoleMain, RelPath: fmt.Sprintf("%d.mkv", n), TaskID: id}); err != nil {
				t.Fatal(err)
			}
		}
		ids = append(ids, id)
	}
	return workID, ids
}

func (e *env) listedTasks(t *testing.T) map[int64]string {
	t.Helper()
	resp, raw := e.do(t, "GET", "/api/v1/tasks", nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("任务列表 %d %s", resp.StatusCode, raw)
	}
	var got struct {
		Tasks []struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	out := map[int64]string{}
	for _, task := range got.Tasks {
		out[task.ID] = task.Status
	}
	return out
}

// 单个删除接口不删文件时也只是移出列表，视频不会失去目录；清空媒体库仍要删到它。
func TestDeleteTaskWithoutFilesOnlyHidesIt(t *testing.T) {
	e := newEnv(t)
	_, ids := e.seedTasks(t, "completed", "failed")
	e.send(t, "DELETE", fmt.Sprintf("/api/v1/tasks/%d", ids[0]), "", http.StatusOK)
	if got := e.listedTasks(t); len(got) != 1 || got[ids[1]] != "failed" {
		t.Fatalf("列表 = %v", got)
	}
	if _, err := e.st.GetTask(ids[0]); err != nil {
		t.Fatalf("有文件的任务被真的删掉了：%v", err)
	}
	e.send(t, "POST", "/api/v1/library/reset", `{"confirm":true}`, http.StatusOK)
	if all, _ := e.st.ListTasks(""); len(all) != 0 {
		t.Fatalf("清空后还剩 %d 条任务", len(all))
	}
}

type bulkResult struct {
	Done    int    `json:"done"`
	Skipped int    `json:"skipped"`
	Failed  int    `json:"failed"`
	Error   string `json:"error"`
}

func (e *env) bulk(t *testing.T, op string, ids []int64) bulkResult {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"op": op, "ids": ids})
	resp, raw := e.do(t, "POST", "/api/v1/tasks/ops", strings.NewReader(string(body)), "application/json")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s = %d %s", op, resp.StatusCode, raw)
	}
	var got bulkResult
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// 混着选也行：只处理状态对得上的，其他的和已经不在的都跳过。
func TestBulkTaskOps(t *testing.T) {
	all := []string{"waiting", "paused", "failed", "completed"}
	for _, c := range []struct {
		op   string
		want bulkResult
		left []string // 之后列表里各任务的状态，空串 = 不在列表里
	}{
		{"pause", bulkResult{Done: 1, Skipped: 4}, []string{"paused", "paused", "failed", "completed"}},
		{"resume", bulkResult{Done: 1, Skipped: 4}, []string{"waiting", "waiting", "failed", "completed"}},
		{"retry", bulkResult{Done: 1, Skipped: 4}, []string{"waiting", "paused", "waiting", "completed"}},
		{"dismiss", bulkResult{Done: 4, Skipped: 1}, []string{"", "", "", ""}},
		{"delete", bulkResult{Done: 4, Skipped: 1}, []string{"", "", "", ""}},
	} {
		t.Run(c.op, func(t *testing.T) {
			e := newEnv(t)
			_, ids := e.seedTasks(t, all...)
			if got := e.bulk(t, c.op, append([]int64{9999}, ids...)); got != c.want {
				t.Fatalf("结果 = %+v，want %+v", got, c.want)
			}
			listed := e.listedTasks(t)
			for i, id := range ids {
				if listed[id] != c.left[i] {
					t.Errorf("原来是 %s 的任务现在是 %q，want %q", all[i], listed[id], c.left[i])
				}
			}
			kept, _ := e.st.ListTasks("")
			if want := map[string]int{"dismiss": 1, "delete": 0}[c.op]; c.op == "dismiss" || c.op == "delete" {
				if len(kept) != want {
					t.Fatalf("库里还剩 %d 条，want %d", len(kept), want)
				}
			}
		})
	}
}

// 一条失败不影响其他的，并且说得出原因。
func TestBulkTaskOpsReportsFirstFailure(t *testing.T) {
	e := newEnv(t)
	_, ids := e.seedTasks(t, "waiting", "waiting")
	broken, _ := e.st.GetTask(ids[0])
	broken.ExternalID = "下载器里没有"
	if err := e.st.MarkTaskSubmitted(broken); err != nil {
		t.Fatal(err)
	}
	got := e.bulk(t, "pause", ids)
	if got.Done != 1 || got.Failed != 1 || got.Error == "" {
		t.Fatalf("结果 = %+v", got)
	}
}

func TestBulkTaskOpsRejectsBadRequests(t *testing.T) {
	e := newEnv(t)
	for _, body := range []string{`{"op":"pause","ids":[]}`, `{"op":"explode","ids":[1]}`, `{`} {
		if resp, raw := e.do(t, "POST", "/api/v1/tasks/ops", strings.NewReader(body), "application/json"); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s = %d %s，want 400", body, resp.StatusCode, raw)
		}
	}
}

// 一次批量只记一条日志，写明做了什么、哪些任务、几个成功。
func TestBulkTaskOpsLogsOnce(t *testing.T) {
	e := newEnv(t)
	_, ids := e.seedTasks(t, "waiting", "waiting", "completed")
	body := fmt.Sprintf(`{"op":"pause","ids":[%d,%d,%d]}`, ids[0], ids[1], ids[2])
	got := e.send(t, "POST", "/api/v1/tasks/ops", body, http.StatusOK)
	if got.Msg != "批量暂停下载" || attr(got, "done") != "2" || attr(got, "skipped") != "1" || !strings.Contains(attr(got, "tasks"), "《长篇番》 - S01E02") {
		t.Fatalf("操作日志 = %+v", got)
	}
}
