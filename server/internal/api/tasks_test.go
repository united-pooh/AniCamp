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
