package media

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// fakeSong 是放进某一集里的一段声音：同名的在各集里内容相同；at 是整集里的开始秒。
type fakeSong struct {
	name    string
	at, len float64
}

type fakeEp struct {
	no    float64
	group string
	dur   float64 // 0 = 24 分钟
	songs []fakeSong
}

// fakeShow 用假指纹搭一部作品，记下每次读了哪个文件，不需要 ffmpeg / fpcalc。
type fakeShow struct {
	t      *testing.T
	m      *Service
	workID int64
	eps    map[int64]fakeEp
	loads  []string
	broken map[int64]bool
}

func newFakeShow(t *testing.T) *fakeShow {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	workID, err := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "测试番"})
	if err != nil {
		t.Fatal(err)
	}
	return &fakeShow{t: t, m: New(st, nil, nil, t.TempDir(), func() string { return "" }), workID: workID, eps: map[int64]fakeEp{}, broken: map[int64]bool{}}
}

func (s *fakeShow) add(e fakeEp) int64 {
	s.t.Helper()
	if e.dur == 0 {
		e.dur = 1440
	}
	if e.group == "" {
		e.group = "甲组"
	}
	st := s.m.st
	ep, err := st.UpsertEpisode(&store.Episode{WorkID: s.workID, BgmEpID: int64(e.no), Type: store.EpMain, Sort: e.no, EpNo: e.no})
	if err != nil {
		s.t.Fatal(err)
	}
	rel, _, err := st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: e.group, Infohash: fmt.Sprintf("%s-%g", e.group, e.no)})
	if err != nil {
		s.t.Fatal(err)
	}
	id, err := st.InsertFile(&store.File{WorkID: s.workID, EpisodeID: ep, ReleaseID: rel, Role: store.RoleMain, RelPath: fmt.Sprintf("%s-%g.mkv", e.group, e.no)})
	if err != nil {
		s.t.Fatal(err)
	}
	s.eps[id] = e
	return id
}

func fakeNoise(seed int64, sec float64) []uint32 {
	r := rand.New(rand.NewSource(seed))
	out := make([]uint32, int(sec/fpItemSec))
	for i := range out {
		out[i] = r.Uint32()
	}
	return out
}

func (s *fakeShow) load(id int64, kind string) (fpTrack, error) {
	s.loads = append(s.loads, fmt.Sprintf("%d%s", id, kind))
	if s.broken[id] {
		return fpTrack{}, os.ErrNotExist
	}
	e := s.eps[id]
	start, length := fpRange(kind, e.dur)
	items := fakeNoise(id*100+int64(len(kind+e.group))+int64(kind[0]), length)
	for _, song := range e.songs {
		if song.at < start || song.at >= start+length {
			continue
		}
		seed := int64(0)
		for _, c := range song.name {
			seed = seed*131 + int64(c)
		}
		copy(items[int((song.at-start)/fpItemSec):], fakeNoise(seed, song.len))
	}
	return fpTrack{start: start, dur: e.dur, items: items}, nil
}

// open 相当于打开一次播放页触发的指纹检测，返回这次读了几段音频。
func (s *fakeShow) open(id int64) int {
	s.t.Helper()
	s.loads = nil
	if err := s.m.comparePeers(context.Background(), id, s.load); err != nil {
		s.t.Fatal(err)
	}
	return len(s.loads)
}

func (s *fakeShow) want(id int64, kind string, start, end float64) {
	s.t.Helper()
	all, err := s.m.st.ListSkips(id)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, sg := range all {
		if sg.Source == store.SkipFingerprint && sg.Kind == kind {
			if math.Abs(sg.StartSec-start) > 1 || math.Abs(sg.EndSec-end) > 1 {
				s.t.Errorf("第 %g 集 %s = %.1f–%.1f，应为 %.0f–%.0f", s.eps[id].no, kind, sg.StartSec, sg.EndSec, start, end)
			}
			return
		}
	}
	if end > 0 {
		s.t.Errorf("第 %g 集没找到 %s，应为 %.0f–%.0f", s.eps[id].no, kind, start, end)
	}
}

func (s *fakeShow) wantNone(id int64, kind string) {
	s.t.Helper()
	all, _ := s.m.st.ListSkips(id)
	if n := fingerprintLen(all, kind); n > 0 {
		s.t.Errorf("第 %g 集不该有 %s，却存了 %.1f 秒", s.eps[id].no, kind, n)
	}
}

// 先比到的那一集没放片头：片尾找到了，片头也得接着和别的集比。
func TestCompareKeepsLookingForMissingOP(t *testing.T) {
	s := newFakeShow(t)
	ed := fakeSong{"ed", 1340, 88}
	e1 := s.add(fakeEp{no: 1, songs: []fakeSong{ed}})
	e2 := s.add(fakeEp{no: 2, songs: []fakeSong{{"op", 59, 90}, ed}})
	e3 := s.add(fakeEp{no: 3, songs: []fakeSong{{"op", 141, 90}, ed}})
	s.open(e2)
	s.want(e2, "op", 59, 149)
	s.want(e2, "ed", 1340, 1428)
	s.want(e3, "op", 141, 231) // 比对的另一集也一起存
	s.want(e1, "ed", 1340, 1428)
	s.wantNone(e1, "op")
}

// 旧版本只存下了片尾的文件，再打开时补上片头，片尾不重算。
func TestCompareFillsOldResult(t *testing.T) {
	s := newFakeShow(t)
	e1 := s.add(fakeEp{no: 1, songs: []fakeSong{{"op", 59, 90}, {"ed", 1340, 88}}})
	e2 := s.add(fakeEp{no: 2, songs: []fakeSong{{"op", 141, 90}, {"ed", 1340, 88}}})
	if err := s.m.st.UpsertSkip(store.SkipSegment{FileID: e2, Kind: "ed", StartSec: 1340, EndSec: 1428, Source: store.SkipFingerprint}); err != nil {
		t.Fatal(err)
	}
	if n := s.open(e2); n != 2 {
		t.Errorf("只该读两集的开头，读了 %v", s.loads)
	}
	s.want(e2, "op", 141, 231)
	s.want(e1, "op", 59, 149)
}

// 没有片头的集：比完一遍就记住，再打开不重算；有新集入库时只比新的。
func TestCompareRemembersEpisodesWithoutOP(t *testing.T) {
	s := newFakeShow(t)
	ed := fakeSong{"ed", 1340, 88}
	e1 := s.add(fakeEp{no: 1, songs: []fakeSong{ed}})
	s.add(fakeEp{no: 2, songs: []fakeSong{{"op", 59, 90}, ed}})
	s.add(fakeEp{no: 3, songs: []fakeSong{{"op", 141, 90}, ed}})
	if s.open(e1) == 0 {
		t.Fatal("第一次打开应该去比对")
	}
	if n := s.open(e1); n != 0 {
		t.Errorf("比过了还重算：%v", s.loads)
	}
	s.add(fakeEp{no: 4, songs: []fakeSong{{"op", 45, 90}, ed}})
	if n := s.open(e1); n != 2 {
		t.Errorf("新入库一集，只该读它和自己的开头，读了 %v", s.loads)
	}
	s.wantNone(e1, "op")
}

// 正常长度的集里，十几秒的相同配乐（预告、转场）不是片尾；要接着找到真正的那段。
func TestCompareIgnoresShortJingle(t *testing.T) {
	s := newFakeShow(t)
	jingle := func(at float64) fakeSong { return fakeSong{"预告", at, 19} }
	e1 := s.add(fakeEp{no: 1, songs: []fakeSong{jingle(1300)}})
	e2 := s.add(fakeEp{no: 2, songs: []fakeSong{jingle(1410), {"ed", 1310, 90}}})
	s.add(fakeEp{no: 3, songs: []fakeSong{jingle(1410), {"ed", 1312, 90}}})
	s.open(e2)
	s.want(e2, "ed", 1310, 1400)
	s.open(e1)
	s.wantNone(e1, "ed")
}

// 泡面番的片头只有十几二十秒，要认；也不能同时当成片尾。
func TestCompareShortEpisodes(t *testing.T) {
	s := newFakeShow(t)
	e1 := s.add(fakeEp{no: 1, dur: 240, songs: []fakeSong{{"op", 5, 20}}})
	s.add(fakeEp{no: 2, dur: 240, songs: []fakeSong{{"op", 12, 20}}})
	s.open(e1)
	s.want(e1, "op", 5, 25)
	s.wantNone(e1, "ed")
}

// 不同字幕组的集可以互相比；同一集的另一个版本不能比（整段都一样）。
func TestComparePeersAcrossSubgroups(t *testing.T) {
	s := newFakeShow(t)
	op := func(at float64) []fakeSong { return []fakeSong{{"op", at, 90}} }
	e1 := s.add(fakeEp{no: 1, group: "甲组", songs: op(30)})
	e1b := s.add(fakeEp{no: 1, group: "乙组", songs: op(30)})
	e2b := s.add(fakeEp{no: 2, group: "乙组", songs: op(60)})
	e2 := s.add(fakeEp{no: 2, group: "甲组", songs: op(61)})
	peers, err := s.m.st.PeerFiles(e1)
	if err != nil || len(peers) != 1 || peers[0].ID != e2 {
		t.Fatalf("第 1 集甲组该和第 2 集甲组比：%+v %v", peers, err)
	}
	if peers, _ := s.m.st.PeerFiles(e1b); len(peers) != 1 || peers[0].ID != e2b {
		t.Fatalf("第 1 集乙组该和第 2 集乙组比：%+v", peers)
	}
	e3 := s.add(fakeEp{no: 3, group: "丙组", songs: op(100)})
	s.open(e3)
	s.want(e3, "op", 100, 190)
}

// 长篇里没有片头的集：只和最近的 12 集比；读不出来的文件不占名额，下次还会再试。
func TestCompareLimitsPeersAndRetriesBroken(t *testing.T) {
	s := newFakeShow(t)
	var ids []int64
	for n := 1; n <= 30; n++ {
		ids = append(ids, s.add(fakeEp{no: float64(n)}))
	}
	s.broken[ids[1]] = true
	s.open(ids[0])
	compared, err := s.m.st.ComparedPeers(ids[0], "op")
	if err != nil || len(compared) != fpMaxPeers || compared[ids[1]] || !compared[ids[13]] {
		t.Fatalf("该比第 3–14 集：%v %v", compared, err)
	}
	s.broken[ids[1]] = false
	s.open(ids[0])
	if compared, _ := s.m.st.ComparedPeers(ids[0], "op"); !compared[ids[1]] {
		t.Error("第 2 集能读了，应该补比")
	}
}

// 找到更完整的一段时换掉旧的短区间；手动标记不受影响。
func TestCompareUpgradesShorterSegment(t *testing.T) {
	s := newFakeShow(t)
	e1 := s.add(fakeEp{no: 1, songs: []fakeSong{{"op", 30, 90}}})
	s.add(fakeEp{no: 2, songs: []fakeSong{{"op", 60, 50}}}) // 后半段被盖住了
	s.add(fakeEp{no: 3, songs: []fakeSong{{"op", 80, 90}}})
	manual := store.SkipSegment{FileID: e1, Kind: "op", StartSec: 31, EndSec: 121, Source: store.SkipManual}
	if err := s.m.st.UpsertSkip(manual); err != nil {
		t.Fatal(err)
	}
	s.open(e1)
	s.want(e1, "op", 30, 120)
	all, _ := s.m.st.ListSkips(e1)
	if got := ResolveSkips(all); len(got) != 1 || got[0] != manual {
		t.Errorf("手动标记应该优先：%+v", got)
	}
}

func TestFpRange(t *testing.T) {
	for _, c := range []struct {
		kind               string
		dur, start, length float64
	}{
		{"op", 1440, 0, 360}, {"ed", 1440, 1080, 360},
		{"op", 240, 0, 120}, {"ed", 240, 120, 120},
	} {
		if start, length := fpRange(c.kind, c.dur); start != c.start || length != c.length {
			t.Errorf("fpRange(%s, %.0f) = %.0f, %.0f", c.kind, c.dur, start, length)
		}
	}
}
