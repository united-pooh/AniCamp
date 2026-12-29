package api

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// 其他视频目录：设置里加上才能放，删除只去掉记录。
func TestMediaDirs(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "01.mkv")
	if err := os.WriteFile(path, []byte("视频"), 0o644); err != nil {
		t.Fatal(err)
	}
	work, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "某番"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: work, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	id, err := e.st.InsertFile(&store.File{WorkID: work, EpisodeID: ep, Role: store.RoleMain, Path: filepath.ToSlash(path)})
	if err != nil {
		t.Fatal(err)
	}
	want := func(method, url, body string, code int) {
		t.Helper()
		if resp, raw := e.do(t, method, url, strings.NewReader(body), "application/json"); resp.StatusCode != code {
			t.Errorf("%s %s：%d %s，应为 %d", method, url, resp.StatusCode, raw, code)
		}
	}
	stream := fmt.Sprintf("/api/v1/files/%d/stream", id)
	want("GET", stream, "", 403)

	var set map[string]any
	e.json(t, "GET", "/api/v1/settings", "", 200, &set)
	set["mediaDirs"] = []string{"", dir + string(filepath.Separator)}
	e.json(t, "PUT", "/api/v1/settings", toJSON(t, set), 200, &set)
	if got, _ := e.st.MediaDirs(); !slices.Equal(got, []string{dir}) {
		t.Fatalf("存下来的 = %q", got)
	}
	delete(set, "mediaDirs") // 旧页面
	want("PUT", "/api/v1/settings", toJSON(t, set), 200)
	set["mediaDirs"] = []string{"老番"}
	want("PUT", "/api/v1/settings", toJSON(t, set), 400)
	if got, _ := e.st.MediaDirs(); len(got) != 1 {
		t.Fatalf("旧页面保存以后 = %q", got)
	}
	want("GET", stream, "", 200)

	want("DELETE", fmt.Sprintf("/api/v1/files/%d?deleteFile=true", id), "", 500)
	if _, err := e.st.GetFile(id); err != nil {
		t.Fatalf("没删成，记录该还在：%v", err)
	}
	want("DELETE", fmt.Sprintf("/api/v1/files/%d", id), "", 200)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("视频不该动：%v", err)
	}
}

func TestNamedAlike(t *testing.T) {
	file := func(path, role string) store.File { return store.File{Path: path, Role: role} }
	hd, bd, other := file("甲/01 1080p.mkv", "main"), file("甲/01 BD.mkv", "main"), file("乙/01.mkv", "main")
	all := []store.File{hd, bd, other}
	for _, c := range []struct {
		sub  string
		want [3]bool
	}{
		{"甲/01 1080p.sc.ass", [3]bool{true, false, false}},
		{"甲/01 BD.ass", [3]bool{false, true, false}},
		{"甲/第一集.ass", [3]bool{true, true, false}},
		{"丙/01.ass", [3]bool{true, true, true}},
	} {
		for i, v := range all {
			if got := namedAlike(&v, file(c.sub, "sub"), all); got != c.want[i] {
				t.Errorf("%s 配 %s = %v", c.sub, v.Path, got)
			}
		}
	}
}
