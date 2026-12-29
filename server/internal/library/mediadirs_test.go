package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// outside 加一个归档目录以外的视频目录，返回它和往里放文件的函数。
func (f *fixture) outside(t *testing.T) (string, func(path, body string) string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "老番")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetMediaDirs([]string{dir}); err != nil {
		t.Fatal(err)
	}
	return dir, func(path, body string) string {
		t.Helper()
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(full)
	}
}

// 其他视频目录里的视频：能查出来、能加进来，但删不掉。
func TestMediaDirIsReadOnly(t *testing.T) {
	f := setup(t)
	f.video(t, "甲/01.mkv", true)
	second := f.episode(t, f.work, 2)
	_, put := f.outside(t)
	video := put("甲/[某组] 甲 - 02 [1080p].mkv", big("二"))
	put("甲/[某组] 甲 - 02 [1080p].danmu.ass", "弹幕")
	put("甲/[某组] 甲 - 02 [1080p].trickplay/320/01.mkv", "x")

	r := f.scan(t)
	if len(r.Extra) != 1 || r.Extra[0].Path != video || r.Extra[0].EpisodeID != second || !r.Extra[0].Ready || len(r.Offline) != 0 {
		t.Fatalf("%+v", r)
	}
	if got, err := Guess(f.st, filepath.ToSlash(filepath.Dir(video)), f.work); err != nil || len(got) != 1 {
		t.Fatalf("选作品后：%+v %v", got, err)
	}
	file, err := Adopt(f.st, Pick{Path: video, WorkID: f.work})
	if err != nil {
		t.Fatal(err)
	}
	if file, _ = f.st.GetFile(file.ID); file.Path != video || file.EpisodeID != second || !file.ReadOnly {
		t.Fatalf("加进来的 = %+v", file)
	}
	if r = f.scan(t); r.Checked != 2 || len(r.Extra)+len(r.Missing) != 0 {
		t.Fatalf("加进来以后：%+v", r)
	}

	mine, _ := f.st.ListFiles()
	if err := Discard(f.st, mine); err == nil {
		t.Fatal("只读目录里的删掉了")
	}
	for _, x := range mine {
		if _, err := os.Stat(archive.Abs(f.root, x.Path)); err != nil {
			t.Errorf("有一个不能删，就一个都不该动：%v", err)
		}
	}
	if n, _ := f.st.CountFiles(); n != 2 {
		t.Fatalf("剩下 %d 条记录，应为 2", n)
	}
}

// 归档目录可以就在这个目录里面：里面的只算一次，还是归档目录的。
func TestMediaDirAroundArchive(t *testing.T) {
	f := setup(t)
	f.put(t, "甲/01.mkv", big("一"))
	if err := f.st.SetMediaDirs([]string{filepath.Dir(f.root)}); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); len(r.Extra) != 1 || r.Extra[0].Path != "甲/01.mkv" {
		t.Fatalf("%+v", r.Extra)
	}
}

// 盘没挂上时不能说里面的视频都丢了；从设置里去掉以后才算。
func TestMediaDirOffline(t *testing.T) {
	f := setup(t)
	f.video(t, "甲/01.mkv", true)
	dir, put := f.outside(t)
	if _, err := Adopt(f.st, Pick{Path: put("甲/02.mkv", big("二")), WorkID: f.work, EpisodeID: f.ep}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+"-盘"); err != nil {
		t.Fatal(err)
	}
	for _, mounted := range []bool{false, true} { // 目录没了，和只剩一个空的挂载点
		if mounted {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if r := f.scan(t); len(r.Offline) != 1 || r.Offline[0] != dir || len(r.Missing) != 0 || r.Checked != 1 {
			t.Fatalf("盘不在（空目录 %v）：%+v", mounted, r)
		}
	}
	if err := f.st.SetMediaDirs(nil); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); len(r.Missing) != 1 || len(r.Offline) != 0 {
		t.Fatalf("去掉以后：%+v", r)
	}
}

// 其他视频目录在，不说明归档目录也在。
func TestMediaDirDoesNotVouchForArchive(t *testing.T) {
	f := setup(t)
	f.video(t, "甲/01.mkv", false)
	_, put := f.outside(t)
	if _, err := f.st.InsertFile(&store.File{WorkID: f.work, EpisodeID: f.ep, Role: store.RoleMain, Path: put("甲/02.mkv", "x")}); err != nil {
		t.Fatal(err)
	}
	f.check(t, false)
}

func TestCheckMediaDirs(t *testing.T) {
	root, a := t.TempDir(), t.TempDir()
	inner, gone := filepath.Join(a, "里面"), filepath.Join(a, "没有")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := CheckMediaDirs(root, []string{" ", " " + a + string(filepath.Separator)}, nil); err != nil || len(got) != 1 || got[0] != a {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := CheckMediaDirs(root, []string{gone}, []string{gone}); err != nil {
		t.Errorf("以前填的，盘没挂上也能存：%v", err)
	}
	for name, dirs := range map[string][]string{
		"不是完整路径": {"老番"}, "没有这个目录": {gone}, "就是归档目录": {root}, "一个套着一个": {a, inner}, "填了两遍": {a, a},
	} {
		if _, err := CheckMediaDirs(root, dirs, nil); err == nil {
			t.Errorf("%s：该拦下", name)
		}
	}
}
