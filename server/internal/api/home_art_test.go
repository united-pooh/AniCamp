package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// 首页的数据和图是两个请求，图包里的名字要和数据里的地址对得上，前端才找得到。
func TestHomeArtMatchesHome(t *testing.T) {
	e := newEnv(t)
	u, _, err := e.st.UserByName("u")
	if err != nil {
		t.Fatal(err)
	}
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 40, 60))); err != nil {
		t.Fatal(err)
	}
	add := func(bgm int64) int64 {
		id, err := e.st.UpsertWork(&store.Work{BgmSubjectID: bgm, TitleCN: "番", Status: "RELEASING", Summary: "很长的简介"})
		if err != nil {
			t.Fatal(err)
		}
		v, err := e.media.SaveCustomImage("poster", id, bytes.NewReader(pic.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.SetWorkImageCustom(id, "poster", v); err != nil {
			t.Fatal(err)
		}
		if err := e.st.SetCollectionStatus(u.ID, id, store.ColDoing); err != nil {
			t.Fatal(err)
		}
		return id
	}
	covers := func() []string {
		t.Helper()
		resp, raw := e.do(t, "GET", "/api/v1/home", nil, "")
		var home struct {
			Doing []struct {
				ID                int64
				CoverURL, Summary string
			}
			Catalog map[string]any
		}
		if err := json.Unmarshal(raw, &home); err != nil || resp.StatusCode != 200 {
			t.Fatalf("首页 = %d %v", resp.StatusCode, err)
		}
		if home.Catalog == nil {
			t.Errorf("首页少了随时会变的状态：%s", raw)
		}
		var urls []string
		for _, w := range home.Doing {
			if w.Summary != "" {
				t.Error("首页用不到简介，不该带上")
			}
			urls = append(urls, w.CoverURL)
			e.media.MakeThumbs(t.Context(), []media.Cover{{URL: w.CoverURL, Custom: w.ID}})
		}
		return urls
	}

	add(1)
	add(2)
	want := covers()
	resp, raw := e.do(t, "GET", "/api/v1/home/art", nil, "")
	_, order, err := media.ReadPack(bytes.NewReader(raw))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("图包 = %d %v", resp.StatusCode, err)
	}
	if len(want) != 2 || !slices.Equal(order, want) {
		t.Errorf("包里是 %v，首页要的是 %v", order, want)
	}

	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/home/art", nil)
	req.Header.Set("If-None-Match", resp.Header.Get("ETag"))
	same, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	same.Body.Close()
	if same.StatusCode != http.StatusNotModified {
		t.Errorf("图没变时再来取 = %d，应为 304", same.StatusCode)
	}

	add(3) // 首页是算好存着的，库一变就要重算
	want = covers()
	if _, raw = e.do(t, "GET", "/api/v1/home/art", nil, ""); len(want) != 3 {
		t.Fatalf("加了一部以后首页上是 %v", want)
	}
	if _, order, _ = media.ReadPack(bytes.NewReader(raw)); !slices.Equal(order, want) {
		t.Errorf("加了一部以后包里是 %v，首页要的是 %v", order, want)
	}

	if resp, err := http.Get(e.srv.URL + "/api/v1/home/art"); err != nil || resp.StatusCode != 401 {
		t.Errorf("没登录 = %v %v，应为 401", resp, err)
	}
}

// 「在追」只先列一截，放送表紧跟在后面：今天的图要排在折起来的那些前面，第一屏才能一起出来。
func TestHomeArtFollowsPageOrder(t *testing.T) {
	work := func(id int64, name string) workDTO { return workDTO{Work: store.Work{ID: id, CoverURL: name}} }
	// 同一部番能看、有更新、又在追，页面上只占一行
	ready := boardCardDTO{Work: work(100, "能看")}
	board := homeBoard{Continue: []boardCardDTO{ready}, Updates: []boardCardDTO{ready}}
	doing := []workDTO{ready.Work}
	for i := range followRows + 1 {
		doing = append(doing, work(int64(i+1), fmt.Sprintf("在追%d", i+1)))
	}
	week := []homeDay{{Weekday: 1, Works: []workDTO{work(201, "周一")}}, {Weekday: 2, Works: []workDTO{work(202, "今天")}}}

	var got []string
	for _, c := range artOf(board, doing, week, 2).covers {
		got = append(got, c.URL)
	}
	var want []string
	for _, w := range doing[:followRows] {
		want = append(want, w.CoverURL)
	}
	want = append(want, "今天")
	for _, w := range doing[followRows:] {
		want = append(want, w.CoverURL)
	}
	want = append(want, "周一")
	if !slices.Equal(got, want) {
		t.Errorf("图的顺序是 %v\n应为 %v", got, want)
	}
}

// 存着的首页要在下一集开播、换一天的时候作废，不能一直等到库有改动。
func TestHomeExpiresAtNextAir(t *testing.T) {
	e := newEnv(t)
	id, err := e.st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "番"})
	if err != nil {
		t.Fatal(err)
	}
	for i, at := range []string{"2026-12-01T10:00:00Z", "2026-12-01T12:30:00Z", "2026-12-08T10:00:00Z"} {
		if _, err := e.st.UpsertEpisode(&store.Episode{WorkID: id, BgmEpID: int64(i + 1), Type: store.EpMain, Sort: float64(i + 1), EpNo: float64(i + 1), AirAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	for now, want := range map[string]string{
		"2026-12-01T11:00:00Z": "2026-12-01T12:30:00Z", // 下一集
		"2026-12-01T12:30:00Z": "2026-12-01T15:00:00Z", // 当天没有了，等日本时间零点
	} {
		got, err := nextHomeChange(e.st, mustParse(t, now))
		if err != nil || !got.Equal(mustParse(t, want)) {
			t.Errorf("%s 之后下一次作废是 %v（%v），应为 %s", now, got, err, want)
		}
	}
}

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}
