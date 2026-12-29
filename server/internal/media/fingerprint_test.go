package media

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// makeEpisode 生成一集：前 30 秒是两集共用的「片头」（固定的旋律），后面 60 秒是这一集独有的内容。
func makeEpisode(t *testing.T, dir string, n int) string {
	t.Helper()
	ffmpeg, _ := exec.LookPath("ffmpeg")
	out := filepath.Join(dir, fmt.Sprintf("ep%02d.mkv", n))
	// 片头：几个音高随时间变化的正弦叠加，频谱结构丰富，指纹稳定
	intro := "aevalsrc=0.3*sin(2*PI*(440+220*sin(2*PI*0.25*t))*t)+0.2*sin(2*PI*(660+110*sin(2*PI*0.4*t))*t):s=44100:d=30"
	// 正片：每集不同的旋律
	body := fmt.Sprintf("aevalsrc=0.3*sin(2*PI*(%d+150*sin(2*PI*%.2f*t))*t)+0.2*sin(2*PI*(%d+80*sin(2*PI*0.7*t))*t):s=44100:d=60", 300+97*n, 0.13*float64(n), 900+53*n)
	cmd := exec.Command(ffmpeg, "-v", "error",
		"-f", "lavfi", "-i", "color=c=black:s=160x90:r=10:d=90",
		"-f", "lavfi", "-i", intro, "-f", "lavfi", "-i", body,
		"-filter_complex", "[1:a][2:a]concat=n=2:v=0:a=1[a]",
		"-map", "0:v", "-map", "[a]", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成第 %d 集失败：%v %s", n, err, b)
	}
	return out
}

// waitFingerprint 等这个文件的后台指纹检测跑完。
func waitFingerprint(m *Service, fileID int64, deadline time.Time) {
	for running := true; running && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		m.mu.Lock()
		running = m.fpRunning[fileID]
		m.mu.Unlock()
	}
}

// D23 端到端：同作品同字幕组的两集 → 播放时查跳过区间 → 后台用真实 fpcalc 做指纹比对 → 两集都写回片头区间。
func TestFingerprintDetectsSharedIntroEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("fpcalc"); err != nil {
		t.Skip("本机没有 fpcalc（Docker 镜像 / verify 构建里有）")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("本机没有 ffmpeg")
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "archive")
	if err := os.MkdirAll(archive, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSetting("archiveRoot", archive); err != nil {
		t.Fatal(err)
	}
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "指纹测试番"})
	var files []int64
	for n := 1; n <= 2; n++ {
		makeEpisode(t, archive, n)
		ep, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: int64(n), Type: store.EpMain, Sort: float64(n), EpNo: float64(n)})
		rel, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "同一字幕组", Infohash: fmt.Sprintf("h%d", n)})
		tid, _ := st.InsertTask(&store.Task{WorkID: workID, EpisodeID: ep, ReleaseID: rel, Downloader: "fake", SavePath: archive, Status: store.TaskCompleted})
		fid, _ := st.InsertFile(&store.File{WorkID: workID, EpisodeID: ep, ReleaseID: rel, Role: store.RoleMain, Path: fmt.Sprintf("ep%02d.mkv", n), TaskID: tid})
		files = append(files, fid)
	}

	m := New(st, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	f, _ := st.GetFile(files[0])
	w, _ := st.GetWork(workID)
	ep, _ := st.GetEpisode(f.EpisodeID)
	// 第一次查：还没有数据，触发后台指纹检测（作品没有 MAL ID，不会去 AniSkip）
	if _, err := m.SkipsFor(context.Background(), f, filepath.Join(archive, f.Path), w, ep, 90); err != nil {
		t.Fatal(err)
	}
	var opA, opB *store.SkipSegment
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) && (opA == nil || opB == nil) {
		for i, fid := range files {
			segs, _ := st.ListSkips(fid)
			for _, s := range segs {
				if s.Source == store.SkipFingerprint && s.Kind == "op" {
					s := s
					if i == 0 {
						opA = &s
					} else {
						opB = &s
					}
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	// 等后台把片尾也比完：两集没有相同的片尾，片头不能又被当成片尾
	waitFingerprint(m, files[0], deadline)
	for _, fid := range files {
		if all, _ := st.ListSkips(fid); fingerprintLen(all, "ed") > 0 {
			t.Errorf("不该有片尾：%+v", all)
		}
	}
	if opA == nil || opB == nil {
		t.Fatalf("指纹检测没写回片头区间：A=%v B=%v", opA, opB)
	}
	t.Logf("第 1 集片头 %.1f–%.1f 秒，第 2 集片头 %.1f–%.1f 秒", opA.StartSec, opA.EndSec, opB.StartSec, opB.EndSec)
	for _, s := range []*store.SkipSegment{opA, opB} {
		if s.StartSec > 3 || math.Abs(s.EndSec-30) > 4 {
			t.Errorf("片头区间偏差太大：%.1f–%.1f（应约 0–30）", s.StartSec, s.EndSec)
		}
	}
	// 再查一次：按「手动 > 指纹 > AniSkip」返回指纹结果
	segs, err := m.SkipsFor(context.Background(), f, filepath.Join(archive, f.Path), w, ep, 90)
	if err != nil || len(segs) == 0 || segs[0].Source != store.SkipFingerprint {
		t.Fatalf("resolved = %+v %v", segs, err)
	}
	waitFingerprint(m, files[0], deadline) // 关库之前等后台收尾
}
