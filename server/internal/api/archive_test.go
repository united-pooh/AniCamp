package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// 归档目录整个搬走、只改一项设置，视频照样能放；没搬过去会说少了几个；盘不在时说清楚是目录的问题。
func TestChangeArchiveRoot(t *testing.T) {
	e := newEnv(t)
	base := t.TempDir()
	from, to := filepath.Join(base, "旧"), filepath.Join(base, "新")
	if err := os.MkdirAll(filepath.Join(from, "某番"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "某番", "01.mkv"), []byte("视频内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	put := func(root string) (int, map[string]any) {
		t.Helper()
		body := fmt.Sprintf(`{"archiveRoot":%q,"pollMinutes":30,"mikanDomain":"mikanani.me","downloaders":{"active":"fake"}}`, root)
		resp, raw := e.do(t, "PUT", "/api/v1/settings", strings.NewReader(body), "application/json")
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s", raw)
		}
		return resp.StatusCode, got
	}
	if code, got := put(from); code != http.StatusOK || got["archiveRoot"] != from || got["missingFiles"] != nil {
		t.Fatalf("设归档目录 %d %v", code, got)
	}
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	id, err := e.st.InsertFile(&store.File{WorkID: w, EpisodeID: ep, Role: store.RoleMain, Path: "某番/01.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	stream := func() (int, string) {
		resp, raw := e.do(t, "GET", fmt.Sprintf("/api/v1/files/%d/stream", id), nil, "")
		return resp.StatusCode, string(raw)
	}
	if code, body := stream(); code != http.StatusOK || body != "视频内容" {
		t.Fatalf("播放 %d %s", code, body)
	}

	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if code, body := stream(); code != http.StatusServiceUnavailable || !strings.Contains(body, "没挂上") {
		t.Fatalf("目录不在时播放 %d %s", code, body)
	}
	if resp, raw := e.do(t, "POST", "/api/v1/library/verify", nil, ""); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("目录不在时不该报一堆丢失：%d %s", resp.StatusCode, raw)
	}
	if code, got := put(to); code != http.StatusOK || got["missingFiles"] != nil {
		t.Fatalf("换目录 %d %v", code, got)
	}
	if code, body := stream(); code != http.StatusOK || body != "视频内容" {
		t.Fatalf("换目录后播放 %d %s", code, body)
	}

	if code, got := put(filepath.Join(base, "空的")); code != http.StatusOK || got["missingFiles"] != float64(1) {
		t.Fatalf("换到空目录 %d %v", code, got)
	}
	// 盘上的视频全没了、标记也没了：确认一次就能接着用
	empty := filepath.Join(base, "空的")
	if err := os.RemoveAll(empty); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _ := stream(); code != http.StatusServiceUnavailable {
		t.Fatalf("标记没了，播放 %d", code)
	}
	if resp, raw := e.do(t, "POST", "/api/v1/archive/confirm", nil, ""); resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"archiveError":""`) {
		t.Fatalf("确认目录 %d %s", resp.StatusCode, raw)
	}
	if code, _ := stream(); code != http.StatusNotFound {
		t.Fatalf("确认以后，播放 %d，want 404", code)
	}

	if code, got := put(""); code != http.StatusBadRequest {
		t.Fatalf("清空归档目录 %d %v，应当拒绝", code, got)
	}
}

// 检查文件：盘上多出来的能加回来，认错集的能改；给目录指定番以后能重新认集数。
func TestCheckFilesAndAdopt(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	e.json(t, "PUT", "/api/v1/settings", fmt.Sprintf(`{"archiveRoot":%q,"pollMinutes":30,"mikanDomain":"mikanani.me","downloaders":{"active":"fake"}}`, root), http.StatusOK, nil)
	for _, name := range []string{"某番/[组] 某番 - 02 [1080p].mkv", "乱放的/[组] 说不清 - 01.mkv"} {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番"})
	eps := map[int]int64{}
	for n := 1; n <= 2; n++ {
		eps[n], _ = e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: int64(n), Type: store.EpMain, Sort: float64(n), EpNo: float64(n)})
	}
	type extra struct {
		Path      string
		WorkID    int64
		EpisodeID int64
		Ready     bool
	}
	var report struct{ Extra []extra }
	e.json(t, "POST", "/api/v1/library/verify", "", http.StatusOK, &report)
	if len(report.Extra) != 2 {
		t.Fatalf("多出来的 = %+v", report.Extra)
	}
	for _, x := range report.Extra {
		if known := strings.HasPrefix(x.Path, "某番/"); x.Ready != known || (known && x.EpisodeID != eps[2]) {
			t.Errorf("认成 %+v", x)
		}
	}
	var guess struct{ Extra []extra }
	e.json(t, "GET", fmt.Sprintf("/api/v1/library/extra?dir=%s&workId=%d", "%E4%B9%B1%E6%94%BE%E7%9A%84", w), "", http.StatusOK, &guess)
	if len(guess.Extra) != 1 || guess.Extra[0].EpisodeID != eps[1] {
		t.Fatalf("指定番以后 = %+v", guess.Extra)
	}

	body := fmt.Sprintf(`{"items":[{"path":"某番/[组] 某番 - 02 [1080p].mkv","workId":%d},{"path":"../etc/passwd","workId":%d}]}`, w, w)
	op := e.send(t, "POST", "/api/v1/library/adopt", body, http.StatusOK)
	if attr(op, "added") != "1" || attr(op, "failed") != "1" {
		t.Fatalf("操作日志 = %+v", op.Attrs)
	}
	files, _ := e.st.ListFilesByWork(w)
	if len(files) != 1 || files[0].EpisodeID != eps[2] || files[0].Subgroup != "组" {
		t.Fatalf("加回来的 = %+v", files)
	}
	e.json(t, "POST", "/api/v1/library/adopt", `{"items":[]}`, http.StatusBadRequest, nil)
}
