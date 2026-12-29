package api

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

const assText = `[V4+ Styles]
Format: Name, Fontname, Fontsize
Style: Default,没有这个字体,50

[Events]
Format: Layer, Start, End, Style, Text
Dialogue: 0,0:00:01.00,0:00:02.00,Default,第一句{\fnArial}second
`

func (e *env) addFile(t *testing.T, name, role string, raw []byte) (id int64, path string) {
	t.Helper()
	root, err := e.st.ArchiveRoot()
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(root, name)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	work, err := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "某番"})
	if err != nil {
		t.Fatal(err)
	}
	if id, err = e.st.InsertFile(&store.File{WorkID: work, Role: role, Path: name}); err != nil {
		t.Fatal(err)
	}
	return
}

// testFont 找一个本机的字体文件来用。
func testFont(t *testing.T) string {
	for _, p := range []string{os.Getenv("WINDIR") + `\Fonts\arial.ttf`, "/System/Library/Fonts/Supplemental/Arial.ttf"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skip("本机没有 Arial")
	return ""
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type assReply struct {
	Content  string   `json:"content"`
	Fonts    []string `json:"fonts"`
	Missing  []string `json:"missing"`
	Fallback *fontRef `json:"fallback"`
}

func TestASS(t *testing.T) {
	font := testFont(t)
	e := newEnv(t)
	video, _ := e.addFile(t, "01.mkv", store.RoleMain, []byte("x"))
	sub, _ := e.addFile(t, "01.ass", store.RoleSub, []byte("\ufeff"+assText))
	srt, _ := e.addFile(t, "01.srt", store.RoleSub, []byte("1\n"))
	base := "/api/v1/files/" + itoa(video) + "/subtitles/"
	track := func(id int64) string { return base + "f" + itoa(id) + "/ass" }

	// 一个字体都没有：原文照给，说清楚缺什么，没有能代替的
	var got assReply
	e.json(t, "GET", track(sub), "", 200, &got)
	if got.Content != assText || len(got.Fonts) != 0 || got.Fallback != nil || !slices.Equal(got.Missing, []string{"没有这个字体", "Arial"}) {
		t.Fatalf("没有字体时：%+v", got)
	}

	// 设好字体路径：文件里的字体找得到，另外的用备用字体
	dir := t.TempDir()
	raw, err := os.ReadFile(font)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "arial.ttf"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var set map[string]any
	e.json(t, "GET", "/api/v1/settings", "", 200, &set)
	set["fontDir"], set["fallbackFont"] = " "+dir+string(filepath.Separator), font
	e.json(t, "PUT", "/api/v1/settings", toJSON(t, set), 200, &set)
	if set["fontDir"] != dir || set["fallbackFont"] != filepath.Clean(font) {
		t.Errorf("存下来的路径：%v %v", set["fontDir"], set["fallbackFont"])
	}
	var state struct {
		Main, Backup struct {
			Path, Error string
			Fonts       int
		}
		Scanning int
	}
	for range 200 {
		if e.json(t, "GET", "/api/v1/fonts", "", 200, &state); state.Scanning == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state.Main.Fonts != 1 || state.Backup.Fonts != 1 || state.Main.Path != dir {
		t.Errorf("字体状态：%+v", state)
	}
	e.json(t, "GET", track(sub), "", 200, &got)
	if len(got.Fonts) != 1 || got.Fallback == nil || got.Fallback.Name != "Arial" || !slices.Equal(got.Missing, []string{"没有这个字体"}) {
		t.Fatalf("设好字体后：%+v", got)
	}
	for _, u := range []string{got.Fonts[0], got.Fallback.URL} {
		resp, body := e.do(t, "GET", u, nil, "")
		if resp.StatusCode != 200 || string(body) != string(raw) || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
			t.Errorf("取字体 %s：%d，%d 字节，%q", u, resp.StatusCode, len(body), resp.Header.Get("Cache-Control"))
		}
	}

	// 请求不对的都要拦下，字体接口拿不到别的文件
	for path, want := range map[string]int{
		track(srt):                     http.StatusUnprocessableEntity,
		track(video):                   http.StatusBadRequest, // 视频不是字幕
		track(999):                     http.StatusNotFound,
		base + "x1/ass":                http.StatusBadRequest,
		base + "e-1/ass":               http.StatusBadRequest,
		"/api/v1/fonts/arial.ttf":      http.StatusNotFound,
		"/api/v1/fonts/..%2F..%2Ft.db": http.StatusNotFound,
		strings.Replace(base, "subtitles/", "fonts/0", 1):  http.StatusNotFound,
		strings.Replace(base, "subtitles/", "fonts/-1", 1): http.StatusNotFound,
		strings.Replace(base, "subtitles/", "fonts/x", 1):  http.StatusBadRequest,
	} {
		if resp, raw := e.do(t, "GET", path, nil, ""); resp.StatusCode != want {
			t.Errorf("%s：%d %s，应为 %d", path, resp.StatusCode, raw, want)
		}
	}
}

func TestASSUsesAttachedFonts(t *testing.T) {
	font := testFont(t)
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("本机没有 ffmpeg")
	}
	e := newEnv(t)
	sub, _ := e.addFile(t, "01.ass", store.RoleSub, []byte(assText))
	video, path := e.addFile(t, "01.mkv", store.RoleMain, nil)
	if out, err := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=64x36:rate=1:duration=1",
		"-attach", font, "-metadata:s:t:0", "mimetype=font/ttf", path).CombinedOutput(); err != nil {
		t.Skipf("生成不了样片：%v %s", err, out)
	}
	var got assReply
	e.json(t, "GET", "/api/v1/files/"+itoa(video)+"/subtitles/f"+itoa(sub)+"/ass", "", 200, &got)
	if len(got.Fonts) != 1 || !slices.Equal(got.Missing, []string{"没有这个字体"}) {
		t.Fatalf("外挂字幕也该用视频里附带的字体：%+v", got)
	}
	want, _ := os.ReadFile(font)
	if resp, body := e.do(t, "GET", got.Fonts[0], nil, ""); resp.StatusCode != 200 || string(body) != string(want) {
		t.Errorf("取附带的字体：%d，%d 字节", resp.StatusCode, len(body))
	}
}

func TestFontPathsChecked(t *testing.T) {
	e := newEnv(t)
	var set map[string]any
	e.json(t, "GET", "/api/v1/settings", "", 200, &set)
	put := func(key, value string, want int) {
		t.Helper()
		body := map[string]any{}
		for k, v := range set {
			body[k] = v
		}
		body[key] = value
		if resp, raw := e.do(t, "PUT", "/api/v1/settings", strings.NewReader(toJSON(t, body)), "application/json"); resp.StatusCode != want {
			t.Errorf("%s=%q：%d %s，应为 %d", key, value, resp.StatusCode, raw, want)
		}
	}
	gone := filepath.Join(t.TempDir(), "没有这个目录")
	put("fontDir", gone, 400)
	put("fallbackFont", gone, 400)
	put("fontDir", "relative/fonts", 400)

	// 路径存好以后盘掉了：别的设置照样能存
	if err := e.st.SetSetting("fontDir", gone); err != nil {
		t.Fatal(err)
	}
	set["fontDir"] = gone
	put("mikanDomain", "mikanime.tv", 200)
}
