package store

import (
	"strings"
	"testing"
	"time"
)

func TestLightsShowEveryEpisodeState(t *testing.T) {
	st := openTemp(t)
	u, err := st.CreateUser("u", "secret1", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	work := func(bgm int64, releasesAt string) *Work {
		id, err := st.UpsertWork(&Work{BgmSubjectID: bgm, TitleCN: "番", Status: "RELEASING"})
		if err != nil {
			t.Fatal(err)
		}
		return &Work{ID: id, Status: "RELEASING", ReleasesAt: releasesAt}
	}
	eps := func(w *Work, n int, air func(i int) string) []int64 {
		out := make([]int64, n+1)
		for i := 1; i <= n; i++ {
			id, err := st.UpsertEpisode(&Episode{WorkID: w.ID, BgmEpID: w.ID*10000 + int64(i), Type: EpMain, Sort: float64(i), EpNo: float64(i), AirDate: air(i)})
			if err != nil {
				t.Fatal(err)
			}
			out[i] = id
		}
		return out
	}
	release := func(ep int64, r Release) int64 {
		r.EpisodeID = ep
		id, _, err := st.UpsertRelease(&r)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	file := func(w *Work, ep, rel int64) int64 {
		id, err := st.InsertFile(&File{WorkID: w.ID, EpisodeID: ep, ReleaseID: rel, Role: RoleMain, RelPath: "e.mkv"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	progress := func(w *Work, ep int64, pos float64, finished bool) {
		if err := st.UpsertProgress(&Progress{UserID: u.ID, WorkID: w.ID, EpisodeID: ep, PositionSec: pos, DurationSec: 1400, Finished: finished}); err != nil {
			t.Fatal(err)
		}
	}

	// 1 看过 2 看到一半 3 下好没看 4 下载中 5 有发布 6 只有别的组发布 7 没人发布 8 没放送
	a := work(1, "2026-12-18T00:00:00Z")
	a.SubgroupPref = "喵萌"
	if err := st.SetSubgroupPref(a.ID, a.SubgroupPref); err != nil {
		t.Fatal(err)
	}
	ae := eps(a, 8, func(i int) string {
		if i == 8 {
			return "2026-12-25"
		}
		return "2026-12-01"
	})
	af := map[int]int64{}
	for i := 1; i <= 3; i++ {
		af[i] = file(a, ae[i], release(ae[i], Release{Subgroup: "喵萌", Infohash: "h" + string(rune('0'+i))}))
	}
	progress(a, ae[1], 1390, true)
	progress(a, ae[2], 600, false)
	if _, err := st.InsertTask(&Task{WorkID: a.ID, EpisodeID: ae[4], ReleaseID: release(ae[4], Release{Subgroup: "喵萌", Infohash: "h4"}), Downloader: "x", Status: TaskDownloading}); err != nil {
		t.Fatal(err)
	}
	release(ae[5], Release{Subgroup: "喵萌", Infohash: "h5"})
	release(ae[6], Release{Subgroup: "桜都", Infohash: "h6"})

	// 从没查过发布：已放送的只能说「放送了」，不能说「没字幕」
	b := work(2, "")
	eps(b, 3, func(i int) string { return "2026-12-0" + string(rune('0'+i)) })

	// 只有合集：范围里的每一集都能下
	c := work(3, "2026-12-18T00:00:00Z")
	ce := eps(c, 4, func(int) string { return "2026-12-01" })
	release(ce[1], Release{Subgroup: "喵萌", Infohash: "p", Pack: true, EpFrom: 1, EpTo: 3})

	// 长番只给看到的位置附近一段
	// 下好两集没看：从前面那集开始
	g := work(5, "")
	ge := eps(g, 3, func(int) string { return "2026-12-01" })
	progress(g, ge[1], 1390, true)
	gf := file(g, ge[2], 0)
	file(g, ge[3], 0)

	d := work(4, "2026-12-18T00:00:00Z")
	de := eps(d, 300, func(int) string { return "2026-12-01" })
	for i := 1; i <= 200; i++ {
		progress(d, de[i], 1390, true)
	}

	// 后面的先看了，回头还有一集没看完：这一段要看得到那一集
	h := work(6, "2026-12-18T00:00:00Z")
	he := eps(h, 100, func(int) string { return "2026-12-01" })
	for i := 1; i <= 90; i++ {
		progress(h, he[i], 1390, i != 50)
	}
	hf := file(h, he[50], 0)

	// 第一集跳过没看，后面看到第 3 集：接着看第 4 集，不回头
	j := work(7, "")
	je := eps(j, 5, func(int) string { return "2026-12-01" })
	file(j, je[1], 0)
	progress(j, je[2], 1390, true)
	progress(j, je[3], 1390, true)
	jf := file(j, je[4], 0)
	file(j, je[5], 0)

	// 看过的后面没有能看的了：才回到前面跳过的那集
	k := work(8, "")
	ke := eps(k, 3, func(int) string { return "2026-12-01" })
	kf := file(k, ke[1], 0)
	file(k, ke[2], 0)
	progress(k, ke[3], 1390, true)

	got, err := st.Lights(u.ID, []Work{*a, *b, *c, *d, *g, *h, *j, *k}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name string
		w    *Work
		want Lights
	}{
		{"每种状态", a, Lights{Total: 8, Cells: "sprdaowf", PlayFile: af[2], PlayEp: 2}},
		{"有两集能看", g, Lights{Total: 3, Cells: "srr", PlayFile: gf, PlayEp: 2}},
		{"跳过了第一集", j, Lights{Total: 5, Cells: "rssrr", PlayFile: jf, PlayEp: 4}},
		{"后面没有能看的", k, Lights{Total: 3, Cells: "rrs", PlayFile: kf, PlayEp: 1}},
		{"没查过发布", b, Lights{Total: 3, Cells: "nnn"}},
		{"合集", c, Lights{Total: 4, Cells: "aaaw"}},
		{"长番", d, Lights{Total: 300, From: 194, Cells: strings.Repeat("s", 6) + strings.Repeat("w", 18)}},
		{"长番回头看", h, Lights{Total: 100, From: 43, Cells: strings.Repeat("s", 6) + "p" + strings.Repeat("s", 17), PlayFile: hf, PlayEp: 50}},
	} {
		if got[x.w.ID] != x.want {
			t.Errorf("%s：%+v，应为 %+v", x.name, got[x.w.ID], x.want)
		}
	}
}

func TestLightsWindow(t *testing.T) {
	for _, c := range []struct{ total, at, from, to int }{
		{12, 5, 0, 12},
		{LightsMax, 3, 0, LightsMax},
		{300, 0, 0, 24},
		{300, 200, 194, 218},
		{300, 300, 276, 300},
	} {
		if from, to := lightsWindow(c.total, c.at); from != c.from || to != c.to {
			t.Errorf("共 %d 看到 %d：%d–%d，应为 %d–%d", c.total, c.at, from, to, c.from, c.to)
		}
	}
}
