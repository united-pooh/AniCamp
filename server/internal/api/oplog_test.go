package api

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func (e *env) ops() []logx.Entry { return e.logs.Entries(logx.Query{Mod: opMod}) }

func attr(e logx.Entry, key string) string {
	for _, a := range e.Attrs {
		if a.K == key {
			return a.V
		}
	}
	return ""
}

func (e *env) send(t *testing.T, method, path, body string, want int) logx.Entry {
	t.Helper()
	before := len(e.ops())
	resp, raw := e.do(t, method, path, strings.NewReader(body), "application/json")
	if resp.StatusCode != want {
		t.Fatalf("%s %s = %d %s，want %d", method, path, resp.StatusCode, raw, want)
	}
	got := e.ops()
	if len(got) != before+1 {
		t.Fatalf("%s %s 记了 %d 条操作日志，want 1", method, path, len(got)-before)
	}
	return got[len(got)-1]
}

// 收藏状态改了多少次都没有日志，出问题时无从查起。
func TestSettingWishIsLogged(t *testing.T) {
	e := newEnv(t)
	id, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 7, TitleCN: "葬送的芙莉莲"})
	got := e.send(t, "PUT", fmt.Sprintf("/api/v1/works/%d/collection", id), `{"status":"wish"}`, http.StatusOK)
	if got.Level != "INFO" || got.Msg != "设置收藏状态" || attr(got, "work") != "葬送的芙莉莲" || attr(got, "status") != "未收藏 → 想看" || attr(got, "user") != "u" {
		t.Fatalf("操作日志 = %+v", got)
	}
	got = e.send(t, "PUT", fmt.Sprintf("/api/v1/works/%d/collection", id), `{"status":"dropped"}`, http.StatusOK)
	if attr(got, "status") != "想看 → 抛弃" {
		t.Fatalf("操作日志 = %+v", got)
	}
	got = e.send(t, "PUT", fmt.Sprintf("/api/v1/works/%d/favorite", id), `{"favorite":true}`, http.StatusOK)
	if got.Msg != "设为最爱" || attr(got, "work") != "葬送的芙莉莲" {
		t.Fatalf("操作日志 = %+v", got)
	}
}

func TestFailedOperationIsLoggedWithReason(t *testing.T) {
	e := newEnv(t)
	got := e.send(t, "PUT", "/api/v1/works/999/collection", `{"status":"wish"}`, http.StatusNotFound)
	if got.Level != "WARN" || got.Msg != "设置收藏状态失败" || attr(got, "err") != "作品不存在" {
		t.Fatalf("操作日志 = %+v", got)
	}
}

// 设置里有密码和 token：写明改了哪几项，但值不能进日志。
func TestSettingsLogNamesChangesWithoutSecrets(t *testing.T) {
	e := newEnv(t)
	root, _ := e.st.ArchiveRoot()
	body := `{"archiveRoot":"` + root + `","pollMinutes":15,"mikanDomain":"mikanime.tv","bgmToken":"tok-very-private","downloaders":{"active":"fake","qbittorrent":{"password":"pw-very-private"}}}`
	got := e.send(t, "PUT", "/api/v1/settings", body, http.StatusOK)
	changed := attr(got, "changed")
	for _, want := range []string{"检测间隔 30 分钟 → 15 分钟", "蜜柑域名 mikanani.me → mikanime.tv", "bgm token", "qBittorrent"} {
		if !strings.Contains(changed, want) {
			t.Errorf("changed = %q，缺 %q", changed, want)
		}
	}
	if strings.Contains(changed, "very-private") {
		t.Fatalf("密钥进了日志：%q", changed)
	}
	if got = e.send(t, "PUT", "/api/v1/settings", body, http.StatusOK); attr(got, "changed") != "没有变化" {
		t.Fatalf("操作日志 = %+v", got)
	}
}

func TestWatchingIsLoggedOnceNotEveryReport(t *testing.T) {
	e := newEnv(t)
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 7, TitleCN: "葬送的芙莉莲"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 1, Type: store.EpMain, Sort: 3, EpNo: 3})
	report := func(pos int, finished bool) {
		body := fmt.Sprintf(`{"workId":%d,"episodeId":%d,"positionSec":%d,"durationSec":100,"finished":%v}`, w, ep, pos, finished)
		if resp, raw := e.do(t, "POST", "/api/v1/progress", strings.NewReader(body), "application/json"); resp.StatusCode != http.StatusOK {
			t.Fatalf("上报进度 %d %s", resp.StatusCode, raw)
		}
	}
	for i := 1; i <= 5; i++ {
		report(i*5, false)
	}
	report(96, true)
	report(98, true)
	var msgs []string
	for _, o := range e.ops() {
		if attr(o, "work") == "葬送的芙莉莲" {
			msgs = append(msgs, o.Msg+" "+attr(o, "ep")+" "+attr(o, "status"))
		}
	}
	want := []string{"自动设置收藏状态  未收藏 → 在看", "看完 第 3 集 "}
	if strings.Join(msgs, "|") != strings.Join(want, "|") {
		t.Fatalf("操作日志 = %q，want %q", msgs, want)
	}
	got := e.send(t, "POST", "/api/v1/progress/mark", fmt.Sprintf(`{"workId":%d,"episodeId":%d,"finished":false}`, w, ep), http.StatusOK)
	if got.Msg != "标记为未看" || attr(got, "ep") != "第 3 集" {
		t.Fatalf("操作日志 = %+v", got)
	}
}

func TestPlaybackIsLogged(t *testing.T) {
	e := newEnv(t)
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 7, TitleCN: "葬送的芙莉莲"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 1, Type: store.EpMain, Sort: 3, EpNo: 3})
	f, err := e.st.DB().Exec(`INSERT INTO all_files (work_id, episode_id, path, role, added_at) VALUES (?,?,?,?,?)`, w, ep, "a.mkv", store.RoleMain, "2026-01-01")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := f.LastInsertId()
	path := fmt.Sprintf("/api/v1/files/%d/played", id)
	got := e.send(t, "POST", path, `{"event":"start","mode":"direct","quality":"自动"}`, http.StatusOK)
	if got.Msg != "开始播放" || attr(got, "work") != "葬送的芙莉莲" || attr(got, "ep") != "第 3 集" || attr(got, "quality") != "自动" || attr(got, "mode") != "直接播放" {
		t.Fatalf("操作日志 = %+v", got)
	}
	got = e.send(t, "POST", path, `{"event":"quality","mode":"hls","quality":"2.5 Mbps"}`, http.StatusOK)
	if got.Msg != "切换画质" || attr(got, "mode") != "转码播放" {
		t.Fatalf("操作日志 = %+v", got)
	}
	e.send(t, "POST", path, `{"event":"whatever","mode":"hls"}`, http.StatusBadRequest)
}

// 以后新加会改数据的接口时，忘了记操作日志就在这里报错。
func TestEveryWriteRouteIsLogged(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	exempt := map[string]string{
		"POST /api/v1/home/seen": "进首页时自动发的，不是操作",
		"POST /api/v1/progress":  "每 5 秒一次；看完和自动改状态在里面单独记",
	}
	re := regexp.MustCompile(`^\s*(.*)"((?:POST|PUT|PATCH|DELETE) /api/v1/[^"]+)"`)
	n := 0
	for _, line := range strings.Split(string(src), "\n") {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		n++
		if exempt[m[2]] == "" && !strings.Contains(line, "s.op(") && !strings.Contains(line, "s.opPublic(") {
			t.Errorf("%s 没有记操作日志", m[2])
		}
	}
	if n < 40 {
		t.Fatalf("只认出 %d 个写接口，正则可能失效了", n)
	}
}
