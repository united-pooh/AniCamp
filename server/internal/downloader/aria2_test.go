package downloader

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// ariaStub 按 aria2 手册的字段回 tellStatus：键是 gid。查不到的 gid 和 aria2 一样回 HTTP 400，正文里带错误。
// 收到的请求都记在返回的切片里。
func ariaStub(t *testing.T, tasks map[string]map[string]any) (*Aria2, *[]rpcRequest) {
	t.Helper()
	var calls []rpcRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		calls = append(calls, req)
		switch req.Method {
		case "aria2.addUri":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "new"})
		case "aria2.tellStatus":
			gid := req.Params[0].(string)
			if task, ok := tasks[gid]; ok {
				_ = json.NewEncoder(w).Encode(map[string]any{"result": task})
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": rpcError{Code: 1, Message: "GID " + gid + " is not found"}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "OK"})
		}
	}))
	t.Cleanup(srv.Close)
	return NewAria2(srv.URL, ""), &calls
}

// 种子下完后 aria2 转去做种，状态还是 active，只有 seeder 变成 true；做种可能永远不停，不能等它报 complete。
func TestAria2SeedingCountsAsCompleted(t *testing.T) {
	for _, c := range []struct {
		name, status, seeder, done string
		want                       Status
	}{
		{"还在下", "active", "false", "500", StatusDownloading},
		{"下完在做种", "active", "true", "1000", StatusCompleted},
		{"做种结束", "complete", "", "1000", StatusCompleted},
		{"下到一半暂停", "paused", "false", "500", StatusPaused},
	} {
		a, _ := ariaStub(t, map[string]map[string]any{
			"torrent": {"gid": "torrent", "status": "complete", "followedBy": []string{"bt"}},
			"bt": {
				"gid": "bt", "status": c.status, "seeder": c.seeder, "completedLength": c.done, "totalLength": "1000",
				"dir": "/data/某番", "files": []map[string]string{{"path": "/data/某番/[某组] 某番 - 01.mkv"}},
			},
		})
		got, err := a.Get(context.Background(), "torrent")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != c.want {
			t.Errorf("%s：状态 = %s，应为 %s", c.name, got.Status, c.want)
		}
		files, err := a.Files(context.Background(), "torrent")
		if err != nil || !slices.Equal(files, []string{"[某组] 某番 - 01.mkv"}) {
			t.Errorf("%s：文件清单 = %v %v", c.name, files, err)
		}
	}
}
