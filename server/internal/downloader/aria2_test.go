package downloader

import (
	"context"
	"encoding/json"
	"errors"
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

// aria2 重启后不认识以前的任务：要能和别的报错分开，上层才知道该重新提交。
func TestAria2LostTaskIsNotFound(t *testing.T) {
	a, _ := ariaStub(t, nil)
	if _, err := a.Get(context.Background(), "gone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("查状态：%v", err)
	}
	if err := a.Resume(context.Background(), "gone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("继续：%v", err)
	}
}

// aria2 只能接着跑暂停的任务。出错的只剩一条记录，要重新提交；在跑的和下完的不用动，对它们发 unpause 会报错。
func TestAria2ResumeByStatus(t *testing.T) {
	for _, c := range []struct {
		status  string
		want    error
		unpause bool
	}{
		{"paused", nil, true},
		{"active", nil, false},
		{"complete", nil, false},
		{"error", ErrNotFound, false},
		{"removed", ErrNotFound, false},
	} {
		a, calls := ariaStub(t, map[string]map[string]any{"g": {"gid": "g", "status": c.status}})
		if err := a.Resume(context.Background(), "g"); !errors.Is(err, c.want) {
			t.Errorf("%s：err = %v，应为 %v", c.status, err, c.want)
		}
		sent := slices.ContainsFunc(*calls, func(r rpcRequest) bool { return r.Method == "aria2.unpause" })
		if sent != c.unpause {
			t.Errorf("%s：发了 unpause = %v，应为 %v", c.status, sent, c.unpause)
		}
	}
}

// 重新提交时视频可能已经在盘上：不让 aria2 先核对，它会报「文件已存在」。
func TestAria2AddChecksExistingFiles(t *testing.T) {
	a, calls := ariaStub(t, nil)
	if _, err := a.Add(context.Background(), AddRequest{TorrentURL: "http://x/1.torrent", SavePath: "/data/某番"}); err != nil {
		t.Fatal(err)
	}
	opts := (*calls)[0].Params[1].(map[string]any)
	if opts["check-integrity"] != "true" || opts["dir"] != "/data/某番" {
		t.Errorf("选项 = %v", opts)
	}
}
