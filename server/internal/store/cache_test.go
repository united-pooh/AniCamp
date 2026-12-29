package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	hashA    = "ec5d9900c384926a6d406d95dc8eaae54d8b81bf"
	hashB    = "9ac43785313d3f97b6b6f165b708a7ddb95f092b"
	trackers = "&tr=http%3a%2f%2ft.nyaatracker.com%2fannounce&tr=udp%3a%2f%2ftr.bangumi.moe%3a6969%2fannounce"
)

// 磁链能从种子校验值拼出来的不再存整条，读出来和原来一样。
func TestMagnetsReadBackTheSame(t *testing.T) {
	cases := []struct {
		name, hash, magnet, want string
		short                    bool
	}{
		{"带服务器列表", hashA, "magnet:?xt=urn:btih:" + hashA + trackers, "", true},
		{"同一份列表", hashB, "magnet:?xt=urn:btih:" + hashB + trackers, "", true},
		{"只有校验值", strings.Repeat("a", 40), "magnet:?xt=urn:btih:" + strings.Repeat("a", 40), "", true},
		{"大写的", strings.Repeat("b", 40), "magnet:?xt=urn:btih:" + strings.Repeat("B", 40) + "&dn=x", "magnet:?xt=urn:btih:" + strings.Repeat("b", 40) + "&dn=x", true},
		{"校验值对不上", strings.Repeat("c", 40), "magnet:?xt=urn:btih:" + hashA, "", false},
		{"base32 写法", strings.Repeat("d", 40), "magnet:?xt=urn:btih:5ROZSAGDQSJGU3KANWK5ZDVK4VGYXANP", "", false},
		{"不是真的校验值", "aaaa", "magnet:?xt=urn:btih:aaaa", "", false},
		{"没有磁链也没有校验值", "", "", "", false},
	}
	path := filepath.Join(t.TempDir(), "t.db")
	openAt(t, path, 14, func(st *Store) { // 旧库里整条存着
		if _, err := st.db.Exec(`INSERT INTO works (id, title_cn, created_at, updated_at) VALUES (1, '甲', '', '')`); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`INSERT INTO episodes (id, work_id) VALUES (1, 1), (2, 1)`); err != nil {
			t.Fatal(err)
		}
		for i, c := range cases {
			if _, err := st.db.Exec(`INSERT INTO releases (id, episode_id, magnet, infohash) VALUES (?, 1, ?, ?)`, i+1, c.magnet, c.hash); err != nil {
				t.Fatal(err)
			}
		}
	})
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	check := func(when string, id int64, i int) {
		t.Helper()
		c := cases[i]
		want := c.want
		if want == "" {
			want = c.magnet
		}
		got, err := st.GetRelease(id)
		if err != nil || got.Magnet != want {
			t.Errorf("%s：%s\n读出 %q %v\n应为 %q", when, c.name, got.Magnet, err, want)
		}
		var stored string
		_ = st.db.QueryRow(`SELECT magnet FROM releases WHERE id = ?`, id).Scan(&stored)
		if (stored == "") != (c.short || c.magnet == "") {
			t.Errorf("%s：%s 存的是 %q", when, c.name, stored)
		}
	}
	for i := range cases {
		check("升级后", int64(i+1), i)
	}
	for i, c := range cases {
		id, _, err := st.UpsertRelease(&Release{EpisodeID: 2, Subgroup: c.name, Magnet: c.magnet, Infohash: c.hash})
		if err != nil {
			t.Fatal(err)
		}
		check("新写入", id, i)
		if _, _, err := st.UpsertRelease(&Release{EpisodeID: 2, Subgroup: c.name, Magnet: c.magnet, Infohash: c.hash}); err != nil {
			t.Fatal(err)
		}
		check("再更新", id, i)
	}
	var lists, old int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM magnet_params`).Scan(&lists)
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('follows', 'subscriptions')`).Scan(&old)
	if lists != 2 || old != 0 {
		t.Fatalf("服务器列表存了 %d 份（应为 2），没用的旧表还剩 %d 张", lists, old)
	}
}

// 不在追的番，隔了很久没打开过的发布列表清掉，下次打开再取；用得着的都留着。
func TestPruneReleases(t *testing.T) {
	st := openTemp(t)
	u, _ := st.CreateUser("u", "secret1", true)
	old, recent := time.Now().AddDate(0, 0, -40), time.Now().AddDate(0, 0, -3)
	n := int64(0)
	add := func(at time.Time, origin string, more func(work, ep, rel int64)) (work, rel int64) {
		t.Helper()
		n++
		work, _ = st.UpsertWork(&Work{BgmSubjectID: n, TitleCN: "番"})
		ep, _ := st.UpsertEpisode(&Episode{WorkID: work, BgmEpID: n, Type: EpMain, Sort: 1, EpNo: 1})
		rel, _, err := st.UpsertRelease(&Release{EpisodeID: ep, Infohash: strings.Repeat("a", 39) + string(rune('a'+n)), Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`UPDATE works SET releases_at = ? WHERE id = ?`, at.UTC().Format(time.RFC3339), work); err != nil {
			t.Fatal(err)
		}
		if more != nil {
			more(work, ep, rel)
		}
		return work, rel
	}
	gone, goneRel := add(old, "mikan", nil)
	_, searched := add(old, "search", nil)
	keep := map[string]int64{}
	_, keep["前几天刚看过"] = add(recent, "mikan", nil)
	_, keep["自己加的 RSS，旧的取不回来"] = add(old, "rss:1", nil)
	_, keep["在追"] = add(old, "mikan", func(w, _, _ int64) { _ = st.SetCollectionStatus(u.ID, w, ColDoing) })
	_, keep["有下载"] = add(old, "mikan", func(w, ep, rel int64) {
		_, _ = st.InsertTask(&Task{WorkID: w, EpisodeID: ep, ReleaseID: rel, Downloader: "fake", Status: TaskCompleted})
	})
	_, keep["有视频"] = add(old, "mikan", func(w, ep, rel int64) {
		_, _ = st.InsertFile(&File{WorkID: w, EpisodeID: ep, ReleaseID: rel, Path: "a.mkv"})
	})

	removed, err := st.PruneReleases(time.Now().AddDate(0, 0, -30))
	if err != nil || removed != 2 {
		t.Fatalf("清了 %d 条 %v，应为 2", removed, err)
	}
	for _, id := range []int64{goneRel, searched} {
		if _, err := st.GetRelease(id); err != ErrNotFound {
			t.Errorf("发布 %d 应当清掉：%v", id, err)
		}
	}
	for why, id := range keep {
		if _, err := st.GetRelease(id); err != nil {
			t.Errorf("%s 的不该清：%v", why, err)
		}
	}
	if w, _ := st.GetWork(gone); w.ReleasesAt != "" {
		t.Fatal("清掉以后要当成没查过，下次打开才会再取")
	}
}
