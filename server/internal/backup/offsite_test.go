package backup

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func (f *fixture) offsite(t *testing.T, dir string) {
	t.Helper()
	f.Offsite = func() (string, error) { return dir, nil }
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func exec(t *testing.T, st *store.Store, query string, args ...any) {
	t.Helper()
	if _, err := st.DB().Exec(query, args...); err != nil {
		t.Fatalf("%s：%v", query, err)
	}
}

// 番剧盘常常是大家都能看的共享目录：那一份里不能有任何密钥，但找不回来的东西都要在。
func TestOffsiteCopyHasNoSecrets(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(t.TempDir(), "backups")
	f.offsite(t, dir)

	u, err := f.st.CreateFirstAdmin("admin", "secret1", nil)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := f.st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "某番"})
	ep, _ := f.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	rel, _, _ := f.st.UpsertRelease(&store.Release{EpisodeID: ep, Infohash: "a", Subgroup: "某组", TorrentURL: "https://x/?passkey=SECRET-release"})
	tid, _ := f.st.InsertTask(&store.Task{WorkID: w, EpisodeID: ep, ReleaseID: rel, Downloader: "fake", SavePath: "/x", Status: store.TaskFailed})
	exec(t, f.st, `UPDATE tasks SET error = 'SECRET-task' WHERE id = ?`, tid)
	file, err := f.st.InsertFile(&store.File{WorkID: w, EpisodeID: ep, ReleaseID: rel, TaskID: tid, Role: store.RoleMain, Path: "某番/01.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, f.st, `INSERT INTO work_rss (work_id, url, created_at) VALUES (?, 'https://x/?passkey=SECRET-rss', '')`, w)
	exec(t, f.st, `INSERT INTO sessions (token, user_id, expires_at, created_at) VALUES ('SECRET-session', ?, '', '')`, u.ID)
	exec(t, f.st, `INSERT INTO mcp_tokens (user_id, name, hash, tail, created_at) VALUES (?, 'SECRET-name', 'SECRET-hash', 'SECRET', '')`, u.ID)
	exec(t, f.st, `INSERT INTO mcp_calls (at, user_id, username, source, tool, args, status) VALUES ('', ?, 'admin', '', 'x', 'SECRET-args', 'ok')`, u.ID)
	exec(t, f.st, `INSERT INTO mcp_changes (call_id, kind, object_id, object, field, before, after, restore, applied) VALUES (1, '', 1, '', '', 'SECRET-before', '', '', '')`)
	for k, v := range map[string]string{
		"bgmToken": "SECRET-bgm", "tmdbKey": "SECRET-tmdb", "proxy": `{"url":"http://u:SECRET-proxy@h"}`, "assistant": `{"key":"SECRET-llm"}`,
		"catalogSyncErr": "SECRET-err", "以后新加的": "SECRET-future",
		"downloaders": `{"active":"qbittorrent","qbittorrent":{"password":"SECRET-qb"},"aria2":{"secret":"SECRET-aria2"}}`,
		"archiveRoot": "/data/archive", "pollMinutes": "15", "homeSeenAt:1": "2026-12-29",
	} {
		if err := f.st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(f.custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.custom, "poster-1.png"), []byte("海报"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := f.RunDue(); err != nil {
		t.Fatal(err)
	}
	names := files(t, dir)
	if len(names) != 1 {
		t.Fatalf("番剧盘上 = %v", names)
	}
	out := unzip(t, filepath.Join(dir, names[0]))
	raw, err := os.ReadFile(filepath.Join(out, dbName))
	if err != nil {
		t.Fatal(err)
	}
	if i := bytes.Index(raw, []byte("SECRET")); i >= 0 {
		t.Errorf("番剧盘上的备份里还有 %q", raw[i:min(i+20, len(raw))])
	}
	if got, _ := os.ReadFile(filepath.Join(out, "custom", "poster-1.png")); string(got) != "海报" {
		t.Errorf("自己传的图 = %q", got)
	}

	st, err := store.Open(filepath.Join(out, dbName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got, err := st.GetFile(file); err != nil || got.Path != "某番/01.mkv" || got.Subgroup != "某组" {
		t.Errorf("视频记录 = %+v %v", got, err)
	}
	if n, _ := st.CountUsers(); n != 1 {
		t.Errorf("用户 = %d", n)
	}
	for k, want := range map[string]string{"archiveRoot": "/data/archive", "pollMinutes": "15", "homeSeenAt:1": "2026-12-29", "downloaders": `{"active":"qbittorrent"}`} {
		if got, _ := st.GetSetting(k); got != want {
			t.Errorf("设置 %s = %q，want %q", k, got, want)
		}
	}
	// 正在用的库一点都不能少
	if v, _ := f.st.GetSetting("bgmToken"); v != "SECRET-bgm" {
		t.Error("把正在用的库里的密钥也删了")
	}
}

// 新加一张表时要想清楚：能不能放到番剧盘上。
func TestEveryTableIsClassified(t *testing.T) {
	f := setup(t)
	rows, err := f.st.DB().Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	dropped := []string{"sessions", "mcp_tokens", "mcp_calls", "mcp_changes", "events", "work_rss", "releases", "magnet_params", "tasks"}
	seen := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		seen++
		if slices.Contains(offsiteTables, name) == slices.Contains(dropped, name) {
			t.Errorf("表 %s 要放进 offsiteTables（会存到番剧盘），或者加到这里的 dropped", name)
		}
	}
	if seen != len(offsiteTables)+len(dropped) {
		t.Errorf("有 %d 张表，名单里 %d 张", seen, len(offsiteTables)+len(dropped))
	}
}

// 重装以后是个空库：新库不能把旧库存在番剧盘上的备份清掉。
func TestOffsiteCopyKeepsOtherInstalls(t *testing.T) {
	old, fresh := setup(t), setup(t)
	dir := filepath.Join(t.TempDir(), "backups")
	old.offsite(t, dir)
	fresh.offsite(t, dir)
	if _, err := old.RunDue(); err != nil {
		t.Fatal(err)
	}
	kept := files(t, dir)
	fresh.clock = fresh.clock.Add(time.Hour)
	for range keepOffsite + 3 {
		if _, err := fresh.RunDue(); err != nil {
			t.Fatal(err)
		}
		if _, err := fresh.RunDue(); err != nil { // 没满一天，不多写
			t.Fatal(err)
		}
		fresh.clock = fresh.clock.Add(24 * time.Hour)
	}
	got := files(t, dir)
	if len(got) != keepOffsite+1 || !slices.Contains(got, kept[0]) {
		t.Fatalf("番剧盘上 = %v，want 旧库的 %v 和新库的 %d 份", got, kept, keepOffsite)
	}
}

// 盘没挂上时不写、也不算备份失败；挂回来就补上。写不进去才报错，本机那份照常。
func TestOffsiteCopyWaitsForDisk(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(t.TempDir(), "backups")
	for _, off := range []error{library.ErrOffline, store.ErrNoArchiveRoot} {
		f.Offsite = func() (string, error) { return "", off }
		if _, err := f.RunDue(); err != nil || f.LastError() != "" {
			t.Fatalf("%v：%v %q", off, err, f.LastError())
		}
	}
	f.offsite(t, dir)
	if _, err := f.RunDue(); err != nil {
		t.Fatal(err)
	}
	if len(files(t, dir)) != 1 {
		t.Fatal("盘回来了，没有补上")
	}
	if c := f.LastCopy(); c == nil || c.Dir != dir || !c.ModTime.Equal(f.clock) {
		t.Fatalf("页面上显示的 = %+v", c)
	}

	bad := filepath.Join(t.TempDir(), "文件")
	if err := os.WriteFile(bad, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.offsite(t, bad)
	f.clock = f.clock.Add(24 * time.Hour)
	before := len(f.names(t))
	if did, err := f.RunDue(); err == nil || !did || f.LastError() == "" {
		t.Fatalf("番剧盘写不进去：%v %v %q", did, err, f.LastError())
	}
	if got := len(f.names(t)); got != before+1 {
		t.Fatalf("本机备份 %d 份，want %d", got, before+1)
	}
}
