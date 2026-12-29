package backup

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

type fixture struct {
	*Service
	st     *store.Store
	custom string
	clock  time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "anicamp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{st: st, custom: filepath.Join(data, "custom"), clock: time.Date(2026, 12, 29, 3, 0, 0, 0, time.Local)}
	f.Service = New(st.DB(), filepath.Join(data, "backups"), f.custom)
	f.now = func() time.Time { return f.clock }
	return f
}

func (f *fixture) names(t *testing.T) []string {
	t.Helper()
	list, err := f.List()
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, b := range list {
		out = append(out, b.Name)
	}
	return out
}

func unzip(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	r, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, zf := range r.File {
		p := filepath.Join(dst, filepath.FromSlash(zf.Name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		in, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// 解开备份就是一份能直接用的数据目录：库打得开，自己传的图也在。
func TestBackupRestoresDatabaseAndImages(t *testing.T) {
	f := setup(t)
	id, err := f.st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "某番"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.custom, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"poster-1.png": "海报", ".poster-2.png.tmp": "写到一半的"} {
		if err := os.WriteFile(filepath.Join(f.custom, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := f.Create(Manual)
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "anicamp-20261229-030000.zip" || b.Size == 0 {
		t.Fatalf("备份 = %+v", b)
	}
	full, err := f.Path(b.Name)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(full); info.Mode().Perm() != 0o600 {
		t.Errorf("备份里有密钥，权限应为 600，得到 %v", info.Mode().Perm())
	}
	dir := unzip(t, full)
	st, err := store.Open(filepath.Join(dir, "anicamp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if w, err := st.GetWork(id); err != nil || w.TitleCN != "某番" {
		t.Fatalf("恢复出来的作品 = %+v %v", w, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "custom", "poster-1.png")); string(raw) != "海报" {
		t.Fatalf("恢复出来的图 = %q", raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "custom", ".poster-2.png.tmp")); err == nil {
		t.Fatal("临时文件不该进备份")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(full), ".*")); len(left) != 0 {
		t.Fatalf("留下了临时文件：%v", left)
	}
}

// 自动备份满一天才做下一份，只留最近几份；手动的和旧版留下的 .db 一份都不删。
func TestAutoBackupRotation(t *testing.T) {
	f := setup(t)
	manual, err := f.Create(Manual)
	if err != nil {
		t.Fatal(err)
	}
	legacy := "anicamp-20250101-000000.db"
	if err := os.WriteFile(filepath.Join(f.dir, legacy), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(time.Minute)
	for range keepAuto + 3 {
		if did, err := f.RunDue(); err != nil || !did {
			t.Fatalf("到点了应当备份：%v %v", did, err)
		}
		f.clock = f.clock.Add(23 * time.Hour)
		if did, err := f.RunDue(); err != nil || did {
			t.Fatalf("还没满一天不该再备份：%v %v", did, err)
		}
		f.clock = f.clock.Add(time.Hour)
	}
	names := f.names(t)
	auto := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !strings.Contains(n, "-auto") })
	if len(auto) != keepAuto {
		t.Errorf("自动备份留了 %d 份，want %d：%v", len(auto), keepAuto, auto)
	}
	if !slices.Contains(names, manual.Name) || !slices.Contains(names, legacy) {
		t.Errorf("手动的或旧格式的被删了：%v", names)
	}
}

// 备份失败要报错、不留半截文件，已有的备份原样留着。
func TestFailedBackupKeepsOldOnes(t *testing.T) {
	f := setup(t)
	if _, err := f.Create(Auto); err != nil {
		t.Fatal(err)
	}
	before := f.names(t)
	f.clock = f.clock.Add(48 * time.Hour)
	f.st.Close()
	if _, err := f.RunDue(); err == nil {
		t.Fatal("库读不了，应当报错")
	}
	if got := f.names(t); !slices.Equal(got, before) {
		t.Fatalf("备份列表 = %v，want %v", got, before)
	}
	if f.LastError() == "" {
		t.Fatal("失败原因要留给页面显示")
	}
	if left, _ := filepath.Glob(filepath.Join(f.dir, ".*")); len(left) != 0 {
		t.Fatalf("留下了临时文件：%v", left)
	}
}

func TestPathRejectsOtherFiles(t *testing.T) {
	f := setup(t)
	for _, name := range []string{"../anicamp.db", "anicamp.db", "", "anicamp-20261229-030000.zip/../../x", "anicamp-20261229-030000-auto.txt"} {
		if _, err := f.Path(name); err == nil {
			t.Errorf("%q 不是备份，不该放行", name)
		}
	}
}
