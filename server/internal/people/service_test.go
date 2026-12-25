package people

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
)

// fakeBgm 按地址回固定内容，并数每个地址被访问几次。
type fakeBgm struct {
	mu    sync.Mutex
	hits  map[string]int
	reply map[string]string
	down  bool
}

func (f *fakeBgm) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for p, c := range f.hits {
		if strings.HasPrefix(p, prefix) {
			n += c
		}
	}
	return n
}

func (f *fakeBgm) set(fn func()) {
	f.mu.Lock()
	fn()
	f.mu.Unlock()
}

const crt = `"images":{"medium":"https://lain.bgm.tv/r/400/pic/crt/l/%s.jpg"}`

func newFakeBgm(t *testing.T) (*fakeBgm, *Service) {
	t.Helper()
	img := func(name string) string { return fmt.Sprintf(crt, name) }
	f := &fakeBgm{hits: map[string]int{}, reply: map[string]string{
		"/v0/subjects/400602/persons": `[
			{"id":30,"name":"斎藤圭一郎","type":1,"relation":"导演",` + img("p30") + `},
			{"id":30,"name":"斎藤圭一郎","type":1,"relation":"分镜",` + img("p30") + `}]`,
		"/v0/subjects/400602/characters": `[
			{"id":100,"name":"フリーレン","relation":"主角",` + img("c100") + `,"actors":[
				{"id":10,"name":"種﨑敦美","type":1,` + img("p10") + `},{"id":20,"name":"李蝉妃","type":1,` + img("p20") + `}]},
			{"id":109,"name":"新角色","relation":"配角",` + img("c109") + `,"actors":[{"id":19,"name":"新人","type":1,` + img("p19") + `}]}]`,
		"/v0/persons/10": `{"id":10,"name":"種﨑敦美","type":1,` + img("p10") + `,"stat":{"collects":3001},
			"infobox":[{"key":"简体中文名","value":"种崎敦美"},{"key":"别名","value":[{"k":"罗马字","v":"Tanezaki Atsumi"}]}]}`,
		"/v0/persons/10/characters": `[
			{"id":100,"name":"フリーレン","staff":"主角","subject_id":400602,"subject_type":2,"subject_name":"葬送のフリーレン","subject_name_cn":"葬送的芙莉莲",` + img("c100") + `},
			{"id":300,"name":"ゲーム","staff":"配角","subject_id":9,"subject_type":4,"subject_name":"游戏",` + img("c300") + `}]`,
		"/v0/persons/10/subjects": `[
			{"id":2,"type":2,"name":"第二期","staff":"脚本","image":"https://lain.bgm.tv/pic/cover/l/2.jpg"},
			{"id":2,"type":2,"name":"第二期","staff":"主题歌演出","image":"https://lain.bgm.tv/pic/cover/l/2.jpg"}]`,
		"/v0/persons/19":     `{"id":19,"name":"新人","type":1,"stat":{"collects":1},"infobox":[{"key":"简体中文名","value":"新人中文名"}]}`,
		"/v0/characters/109": `{"id":109,"name":"新角色","infobox":[{"key":"简体中文名","value":"新角色中文名"}]}`,
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.URL.Path]++
		body, ok := f.reply[r.URL.Path]
		down := f.down
		f.mu.Unlock()
		switch {
		case down:
			http.Error(w, "维护中", http.StatusBadGateway)
		case !ok:
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	hub := netx.NewHub()
	bc := bgm.New(hub, netx.NewStatusBoard(), func() string { return "" })
	bc.BaseURL = srv.URL
	s, err := New(filepath.Join(t.TempDir(), "people.db"), bc, hub)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return f, s
}

// importSample 让服务处在「已经导入过数据包」的状态。
func importSample(t *testing.T, s *Service) {
	t.Helper()
	d := newDumpServer(t, buildZip(t, 0))
	s.dumpIndex, s.dumpWait = d.URL+"/latest.json", time.Millisecond
	if st := runImport(t, s); st.Error != "" {
		t.Fatal(st.Error)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("一直没等到：" + what)
}

// 没导入数据包也能用：第一次当场取，之后都走本地。
func TestCreditsAreFetchedOnceThenLocal(t *testing.T) {
	f, s := newFakeBgm(t)
	ctx := context.Background()
	for i := range 3 {
		c, refreshing, err := s.Credits(ctx, LibraryWork{Subject: frieren})
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Staff) != 1 || c.Staff[0].Image == "" || len(c.Cast) != 2 || refreshing {
			t.Fatalf("第 %d 次：%+v refreshing=%v", i+1, c, refreshing)
		}
	}
	if n := f.count("/v0/subjects/"); n != 2 {
		t.Errorf("制作人员和角色各取一次就够，实际访问了 %d 次", n)
	}
	if n := f.count("/v0/persons/") + f.count("/v0/characters/"); n != 0 {
		t.Errorf("没导入过时不该挨个查中文名，实际访问了 %d 次", n)
	}
}

// 导入过之后先给本地的，后台补头像；中配不会变成原版，新出现的人补上中文名。
func TestCreditsRefreshAfterImport(t *testing.T) {
	f, s := newFakeBgm(t)
	importSample(t, s)
	ctx := context.Background()
	c, refreshing, err := s.Credits(ctx, LibraryWork{Subject: frieren})
	if err != nil || !refreshing || c.Cast[0].Name != "芙莉莲" {
		t.Fatalf("应先给本地的：%+v refreshing=%v err=%v", c, refreshing, err)
	}
	eventually(t, "后台更新完", func() bool {
		c, refreshing, err = s.Credits(ctx, LibraryWork{Subject: frieren})
		return err == nil && !refreshing
	})
	if c.Cast[0].Image == "" || len(c.Cast[0].Voices) != 1 || c.Cast[0].Voices[0].Name != "种崎敦美" {
		t.Errorf("头像或原版声优不对：%+v", c.Cast[0])
	}
	if c.Cast[1].Name != "新角色中文名" || c.Cast[1].Voices[0].Name != "新人中文名" {
		t.Errorf("新出现的人和角色应补上中文名：%+v", c.Cast[1])
	}
	if n := f.count("/v0/persons/10"); n != 0 {
		t.Errorf("已有资料的人不用再查，实际 %d 次", n)
	}
}

func (s *Service) backdate(t *testing.T, table, col string, id int64, ago time.Duration) {
	t.Helper()
	if _, err := s.db.sql.Exec(`UPDATE `+table+` SET `+col+` = ? WHERE id = ?`, stamp(time.Now().Add(-ago)), id); err != nil {
		t.Fatal(err)
	}
}

func TestPersonShowsLocalThenRefreshesWhenStale(t *testing.T) {
	f, s := newFakeBgm(t)
	ctx := context.Background()
	p, refreshing, err := s.Person(ctx, 10)
	if err != nil || refreshing {
		t.Fatalf("本地没有时应当场取：%v %v", err, refreshing)
	}
	if p.Name != "种崎敦美" || p.Image == "" || len(p.Characters) != 1 || len(p.Works) != 1 || p.Works[0].Cover == "" {
		t.Fatalf("只该有动画和主要职位：%+v", p)
	}
	if _, refreshing, _ = s.Person(ctx, 10); refreshing || f.count("/v0/persons/10") != 3 {
		t.Errorf("7 天内不该重取：%d 次", f.count("/v0/persons/10"))
	}

	s.backdate(t, "persons", "refreshed_at", 10, 8*24*time.Hour)
	f.set(func() { f.reply["/v0/persons/10/subjects"] = `[]` })
	p, refreshing, err = s.Person(ctx, 10)
	if err != nil || !refreshing || len(p.Works) != 1 {
		t.Fatalf("过期的应先给旧的再后台更新：%+v %v %v", p, refreshing, err)
	}
	eventually(t, "更新完", func() bool { p, refreshing, _ = s.Person(ctx, 10); return !refreshing })
	if len(p.Works) != 0 {
		t.Errorf("应换成新取到的：%+v", p.Works)
	}
	if _, _, err := s.Person(ctx, 999); err != ErrNotFound {
		t.Errorf("bgm 上没有的人应报找不到：%v", err)
	}
}

// bgm 连不上时旧数据照常显示，也不会每次打开都再试一遍。
func TestPersonSurvivesBgmDown(t *testing.T) {
	f, s := newFakeBgm(t)
	importSample(t, s)
	f.set(func() { f.down = true })
	ctx := context.Background()
	p, refreshing, err := s.Person(ctx, 10)
	if err != nil || !refreshing || len(p.Characters) != 1 {
		t.Fatalf("%+v %v %v", p, refreshing, err)
	}
	eventually(t, "放弃更新", func() bool { _, refreshing, _ = s.Person(ctx, 10); return !refreshing })
	n := f.count("/v0/")
	_, _, _ = s.Person(ctx, 10)
	if f.count("/v0/") != n {
		t.Error("刚失败过不该马上再试")
	}
	if _, _, err := s.Person(ctx, 999); err == nil || err == ErrNotFound {
		t.Errorf("本地没有又连不上时应说明原因：%v", err)
	}
}

func TestPersonImageIsLookedUpOnce(t *testing.T) {
	f, s := newFakeBgm(t)
	importSample(t, s)
	ctx := context.Background()
	for range 2 {
		if u, err := s.PersonImage(ctx, 10); err != nil || u == "" {
			t.Fatalf("%q %v", u, err)
		}
		if u, err := s.PersonImage(ctx, 31); err == nil && u != "" {
			t.Errorf("没有头像的人不该给地址：%q", u)
		}
	}
	if n := f.count("/v0/persons/10"); n != 1 {
		t.Errorf("头像地址查一次就够，实际 %d 次", n)
	}
	f.set(func() { f.reply["/v0/persons/30"] = `{"id":30,"name":"斎藤圭一郎","type":1}` })
	for range 2 {
		if u, err := s.PersonImage(ctx, 30); err != nil || u != "" {
			t.Errorf("%q %v", u, err)
		}
	}
	if n := f.count("/v0/persons/30"); n != 1 {
		t.Errorf("没有头像也只查一次，实际 %d 次", n)
	}
}

// 库里的作品自动补：没取过的都补，已完结的不重取，在播的 7 天一次；没导入过时不动。
func TestLibraryWorksAreFilledInBackground(t *testing.T) {
	f, s := newFakeBgm(t)
	works := []LibraryWork{{Subject: frieren, Airing: true}, {Subject: Subject{ID: 777, Name: "bgm 上没有"}}}
	s.FillLibrary(context.Background(), works)
	if f.count("/v0/") != 0 {
		t.Error("没导入过数据包时不该自动去取")
	}
	importSample(t, s)
	fill := func() { s.FillLibrary(context.Background(), works) }
	fill()
	if n, m := f.count("/v0/subjects/400602/"), f.count("/v0/subjects/777/"); n != 2 || m == 0 {
		t.Fatalf("应各取一次：%d %d", n, m)
	}
	before := f.count("/v0/")
	fill()
	if f.count("/v0/") != before {
		t.Error("刚取过或刚失败过的不该再取")
	}
	s.backdate(t, "subjects", "credits_at", frieren.ID, 8*24*time.Hour)
	fill()
	if n := f.count("/v0/subjects/400602/"); n != 4 {
		t.Errorf("在播的超过 7 天应重取：%d", n)
	}
	works[0].Airing = false
	s.backdate(t, "subjects", "credits_at", frieren.ID, 80*24*time.Hour)
	fill()
	if n := f.count("/v0/subjects/400602/"); n != 4 {
		t.Errorf("已完结的不该重取：%d", n)
	}
	// 连不上时整轮停下，不把每部都试一遍，恢复后还能补
	s.backdate(t, "subjects", "credits_at", frieren.ID, 80*24*time.Hour)
	works = []LibraryWork{{Subject: Subject{ID: 1}}, {Subject: Subject{ID: 5}}, {Subject: Subject{ID: 6}}}
	f.set(func() { f.down = true })
	before = f.count("/v0/")
	fill()
	if n := f.count("/v0/") - before; n > 2 {
		t.Errorf("连不上还试了 %d 次", n)
	}
}
