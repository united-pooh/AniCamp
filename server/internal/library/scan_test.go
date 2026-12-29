package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// put 在归档目录里放一个文件，不登记。
func (f *fixture) put(t *testing.T, path, body string) {
	t.Helper()
	full := filepath.Join(f.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) episode(t *testing.T, work int64, no float64) int64 {
	t.Helper()
	id, err := f.st.UpsertEpisode(&store.Episode{WorkID: work, BgmEpID: work*1000 + int64(no), Type: store.EpMain, Sort: no, EpNo: no})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) scan(t *testing.T) *Report {
	t.Helper()
	r, err := Scan(f.st)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func big(seed string) string { return strings.Repeat(seed, 100_000) }

// 视频被移动或改名：靠内容认回来，观看进度和绑定的集都不变。
func TestScanFollowsMovedFiles(t *testing.T) {
	f := setup(t)
	f.put(t, "甲/01.mkv", big("一"))
	f.put(t, "甲/02.mkv", big("二"))
	a, b := f.video(t, "甲/01.mkv", false), f.video(t, "甲/02.mkv", false)
	if r := f.scan(t); r.Checked != 2 || len(r.Missing)+len(r.Extra)+r.Moved != 0 {
		t.Fatalf("什么都没动过：%+v", r)
	}
	if err := os.Rename(filepath.Join(f.root, "甲/01.mkv"), filepath.Join(f.root, "甲/改了名 第一集.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.root, "甲/02.mkv"), filepath.Join(f.root, "02.mkv")); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); r.Moved != 2 || len(r.Missing)+len(r.Extra) != 0 {
		t.Fatalf("搬过之后：%+v", r)
	}
	for id, want := range map[int64]string{a: "甲/改了名 第一集.mkv", b: "02.mkv"} {
		if got, _ := f.st.GetFile(id); got.Path != want {
			t.Errorf("现在记的位置 %q，应为 %q", got.Path, want)
		}
	}
	if err := os.Remove(filepath.Join(f.root, "02.mkv")); err != nil {
		t.Fatal(err)
	}
	f.put(t, "别的.mkv", big("三")) // 大小一样、内容不同：不能乱认
	if r := f.scan(t); r.Moved != 0 || len(r.Missing) != 1 || r.Missing[0].FileID != b || len(r.Extra) != 1 {
		t.Fatalf("真的没了：%+v", r)
	}
}

// 两个登记过的视频内容一样时，光看内容分不清谁是谁：名字也对得上才认，不能把别的集认过来。
func TestScanDoesNotGuessBetweenTwins(t *testing.T) {
	f := setup(t)
	for _, p := range []string{"甲/01.mkv", "甲/02.mkv", "甲/03.mkv"} {
		f.put(t, p, big("同"))
	}
	a, b := f.video(t, "甲/01.mkv", false), f.video(t, "甲/02.mkv", false)
	f.video(t, "甲/03.mkv", false)
	f.scan(t)
	f.put(t, "甲/多出来的 04.mkv", big("同"))
	if err := os.Remove(filepath.Join(f.root, "甲/01.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.root, "别处"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.root, "甲/02.mkv"), filepath.Join(f.root, "别处/02.mkv")); err != nil {
		t.Fatal(err)
	}
	r := f.scan(t)
	if r.Moved != 1 || len(r.Missing) != 1 || r.Missing[0].FileID != a || len(r.Extra) != 1 || r.Extra[0].Path != "甲/多出来的 04.mkv" {
		t.Fatalf("%+v", r)
	}
	if got, _ := f.st.GetFile(b); got.Path != "别处/02.mkv" {
		t.Fatalf("名字没变、只是换了目录的，应当认回来：%q", got.Path)
	}
}

// 盘上有、库里没有的：说得出是哪部番第几集，点一下就加回来。
func TestScanFindsExtraVideos(t *testing.T) {
	f := setup(t)
	second := f.episode(t, f.work, 2)
	other, _ := f.st.UpsertWork(&store.Work{BgmSubjectID: 2, TitleCN: "药屋少女的呢喃", TitleRomaji: "Kusuriya no Hitorigoto"})
	seventh := f.episode(t, other, 7)
	f.video(t, "甲/01.mkv", true)
	f.put(t, "甲/[某组] 甲 - 02 [WebRip 1080p HEVC].mkv", "x")
	f.put(t, "甲/[某组] 甲 - 02 [WebRip 1080p HEVC].ass", "x")
	f.put(t, "下好的/[LoliHouse] Kusuriya no Hitorigoto - 07 [1080p].mkv", "x")
	f.put(t, "不认识/谁知道 - 01.mkv", "x")
	for _, skip := range []string{".anicamp/trash/01.mkv", "@eaDir/01.mkv", "甲/封面.jpg", "甲/CDs/01.flac", "甲/03.mkv.aria2", "甲/03.mkv"} {
		f.put(t, skip, "x")
	}
	r := f.scan(t)
	got := map[string]Extra{}
	for _, x := range r.Extra {
		got[x.Path] = x
	}
	if len(r.Extra) != 4 {
		t.Fatalf("多出来的 = %+v", r.Extra)
	}
	for path, want := range map[string][2]int64{
		"甲/[某组] 甲 - 02 [WebRip 1080p HEVC].mkv":                   {f.work, second},
		"甲/[某组] 甲 - 02 [WebRip 1080p HEVC].ass":                   {f.work, second},
		"下好的/[LoliHouse] Kusuriya no Hitorigoto - 07 [1080p].mkv": {other, seventh},
		"不认识/谁知道 - 01.mkv":                                        {0, 0},
	} {
		if x := got[path]; x.WorkID != want[0] || x.EpisodeID != want[1] || x.Ready != (want[0] > 0) {
			t.Errorf("%s 认成 %+v，应为 %v", path, x, want)
		}
	}

	file, err := Adopt(f.st, Pick{Path: "甲/[某组] 甲 - 02 [WebRip 1080p HEVC].mkv", WorkID: f.work})
	if err != nil {
		t.Fatal(err)
	}
	if file, _ = f.st.GetFile(file.ID); file.EpisodeID != second || file.Subgroup != "某组" || file.Resolution != "1080p" ||
		file.Source != "WebRip" || file.Role != store.RoleMain || !hasFingerprint(file.Hash) {
		t.Fatalf("加回来的 = %+v", file)
	}
	if r = f.scan(t); len(r.Extra) != 3 {
		t.Fatalf("加回来以后还剩 %+v", r.Extra)
	}
}

func TestAdoptRefusesBadPicks(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	f.episode(t, f.work, 2)
	f.video(t, "甲/01.mkv", true)
	f.put(t, "甲/认不出.mkv", "x")
	outside := filepath.Join(filepath.Dir(f.root), "外面.mkv")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	other, _ := f.st.UpsertWork(&store.Work{BgmSubjectID: 2, TitleCN: "乙"})
	for name, p := range map[string]Pick{
		"已经在库里":   {Path: "甲/01.mkv", WorkID: f.work},
		"换个写法也一样": {Path: "甲/../甲/01.mkv", WorkID: f.work},
		"没有这个文件":  {Path: "甲/99.mkv", WorkID: f.work},
		"在目录外面":   {Path: "../外面.mkv", WorkID: f.work},
		"绝对路径":    {Path: outside, WorkID: f.work},
		"是目录":     {Path: "甲", WorkID: f.work},
		"认标记的文件":  {Path: ".anicamp/library.json", WorkID: f.work},
		"认不出第几集":  {Path: "甲/认不出.mkv", WorkID: f.work},
		"没有这部番":   {Path: "甲/认不出.mkv", WorkID: 999, EpisodeID: f.ep},
		"集不是这部番的": {Path: "甲/认不出.mkv", WorkID: other, EpisodeID: f.ep},
	} {
		if _, err := Adopt(f.st, p); err == nil {
			t.Errorf("%s：不该加进来", name)
		}
	}
	if n, _ := f.st.CountFiles(); n != 1 {
		t.Fatalf("登记了 %d 个，应为 1", n)
	}
	if _, err := Adopt(f.st, Pick{Path: "甲/认不出.mkv", WorkID: f.work, EpisodeID: f.ep}); err != nil {
		t.Fatalf("自己选了第几集就可以：%v", err)
	}
}

// 正在下载的目录里都是没下完的文件，不能当成多出来的。
func TestScanSkipsDownloading(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	f.put(t, "甲/02.mkv", "只下了一半")
	rel, _, _ := f.st.UpsertRelease(&store.Release{EpisodeID: f.ep, Infohash: "a"})
	id, err := f.st.InsertTask(&store.Task{WorkID: f.work, EpisodeID: f.ep, ReleaseID: rel, Downloader: "fake", ExternalID: "x",
		SavePath: filepath.Join(f.root, "甲"), Status: store.TaskDownloading})
	if err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); len(r.Extra) != 0 {
		t.Fatalf("没下完的也列出来了：%+v", r.Extra)
	}
	if err := f.st.UpdateTaskState(&store.Task{ID: id, Status: store.TaskCompleted}); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); len(r.Extra) != 1 {
		t.Fatalf("下完了：%+v", r.Extra)
	}
}

// 文件名写着第 4 集，却挂在第 3 集下面：列出来。跨季的绝对集数和用户确认过的不算。
func TestScanDoubtsWrongEpisode(t *testing.T) {
	f := setup(t)
	third, fourth := f.episode(t, f.work, 3), f.episode(t, f.work, 4)
	put := func(ep int64, name string) int64 {
		t.Helper()
		f.put(t, name, name)
		id, err := f.st.InsertFile(&store.File{WorkID: f.work, EpisodeID: ep, Role: store.RoleMain, Path: name})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	wrong := put(third, "[某组] 甲 - 04 [1080p].mkv")
	put(third, "[某组] 甲 - 03 [1080p].mkv")
	put(third, "[某组] 甲 - 51 [1080p].mkv") // 第三季第 3 集写成 51，库里没有第 51 集
	put(third, "没写集数.mkv")
	r := f.scan(t)
	if len(r.Doubt) != 1 || r.Doubt[0].FileID != wrong || r.Doubt[0].EpisodeID != third || r.Doubt[0].SuggestID != fourth {
		t.Fatalf("可疑的 = %+v", r.Doubt)
	}
	if err := f.st.UpdateFileBinding(wrong, third, store.RoleMain, "x"); err != nil {
		t.Fatal(err)
	}
	if r = f.scan(t); len(r.Doubt) != 0 {
		t.Fatalf("确认过还在问：%+v", r.Doubt)
	}
}

// 以前登记的文件没有这种校验值：启动后自动补上，之后被移动也认得回来。
func TestBackfillFingerprints(t *testing.T) {
	f := setup(t)
	id := f.video(t, "甲/01.mkv", true)
	f.video(t, "甲/没了.mkv", false)
	f.check(t, true)
	if n, err := Backfill(f.st); err != nil || n != 1 {
		t.Fatalf("补了 %d 个 %v", n, err)
	}
	if got, _ := f.st.GetFile(id); !hasFingerprint(got.Hash) || got.SizeBytes == 0 {
		t.Fatalf("%+v", got)
	}
	if n, _ := Backfill(f.st); n != 0 {
		t.Fatalf("第二次又补了 %d 个", n)
	}
}

func TestFingerprint(t *testing.T) {
	dir := t.TempDir()
	sums := map[string]string{}
	for name, body := range map[string]string{
		"空": "", "小": "abc", "大": big("a"), "中间不同": big("a")[:50_000] + "b" + big("a")[50_001:],
		"结尾不同": big("a")[:99_999] + "b", "开头不同": "b" + big("a")[1:],
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		size, sum, err := Fingerprint(p)
		if err != nil || size != int64(len(body)) {
			t.Fatalf("%s：%d %v", name, size, err)
		}
		for other, s := range sums {
			if s == sum {
				t.Errorf("%s 和 %s 分不开", name, other)
			}
		}
		sums[name] = sum
	}
}
