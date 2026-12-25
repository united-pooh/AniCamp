package people

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

// 手写的小数据包：字段和官方包一致，内容只有几部作品。
var sampleDump = map[string][]string{
	"subject.jsonlines": {
		`{"id":400602,"type":2,"name":"葬送のフリーレン","name_cn":"葬送的芙莉莲","infobox":"","nsfw":false,"date":"2023-09-29","score":8.5}`,
		`{"id":2,"type":2,"name":"第二期","name_cn":"","nsfw":false,"date":"2026-01-16","score":0}`,
		`{"id":3,"type":1,"name":"漫画","name_cn":"","nsfw":false,"date":"2020-04-28","score":8}`,
		`{"id":4,"type":2,"name":"里番","name_cn":"","nsfw":true,"date":"2020-04-28","score":8}`,
	},
	"subject-persons.jsonlines": {
		`{"person_id":30,"subject_id":400602,"position":2,"appear_eps":""}`,
		`{"person_id":31,"subject_id":400602,"position":67,"appear_eps":""}`,
		`{"person_id":32,"subject_id":400602,"position":5,"appear_eps":""}`,
		`{"person_id":33,"subject_id":3,"position":1,"appear_eps":""}`,
	},
	"subject-characters.jsonlines": {
		`{"character_id":100,"subject_id":400602,"type":1,"order":0}`,
		`{"character_id":100,"subject_id":2,"type":1,"order":0}`,
		`{"character_id":101,"subject_id":400602,"type":2,"order":1}`,
		`{"character_id":102,"subject_id":4,"type":1,"order":0}`,
	},
	"person-characters.jsonlines": {
		`{"person_id":10,"subject_id":400602,"character_id":100,"type":0,"summary":""}`,
		`{"person_id":10,"subject_id":2,"character_id":100,"type":0,"summary":""}`,
		`{"person_id":20,"subject_id":400602,"character_id":100,"type":3,"summary":""}`,
		`{"person_id":11,"subject_id":4,"character_id":102,"type":0,"summary":""}`,
	},
	"person.jsonlines": {
		`{"id":10,"name":"種﨑敦美","type":1,"infobox":"{{Infobox Crt\r\n|简体中文名= 种崎敦美\r\n|别名={\r\n[罗马字|Tanezaki Atsumi]\r\n}\r\n}}","collects":3000}`,
		`{"id":20,"name":"李蝉妃","type":1,"infobox":"","collects":200}`,
		`{"id":30,"name":"斎藤圭一郎","type":1,"infobox":"","collects":500}`,
		`{"id":31,"name":"MADHOUSE","type":2,"infobox":"","collects":900}`,
		`{"id":32,"name":"分镜的人","type":1,"infobox":"","collects":9}`,
		`{"id":33,"name":"漫画家","type":1,"infobox":"","collects":9}`,
		`{"id":11,"name":"不该出现","type":1,"infobox":"","collects":9}`,
	},
	"character.jsonlines": {
		`{"id":100,"role":1,"name":"フリーレン","infobox":"{{Infobox Crt\r\n|简体中文名= 芙莉莲\r\n}}","collects":5000}`,
		`{"id":101,"role":1,"name":"フェルン","infobox":"","collects":4000}`,
	},
	"episode.jsonlines": {`{"id":1}`},
}

// padding 是压不动的填充行，让包大到能在中途断线。
func buildZip(t *testing.T, padding int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	rnd := rand.New(rand.NewSource(1))
	for _, name := range append([]string{"episode.jsonlines"}, dumpFiles...) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "subject.jsonlines" || name == "episode.jsonlines" {
			for i := range padding {
				noise := make([]byte, 60)
				rnd.Read(noise)
				fmt.Fprintf(w, `{"id":%d,"type":4,"name":"%x"}`+"\n", 1_000_000+i, noise)
			}
		}
		for _, line := range sampleDump[name] {
			fmt.Fprintln(w, line)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type dumpServer struct {
	*httptest.Server
	raw    []byte
	chunk  atomic.Int64 // 每个响应最多发这么多字节就掐断，0 = 不掐
	sent   atomic.Int64
	refuse atomic.Bool // 不支持 Range
	block  chan struct{}
	once   sync.Once
}

func newDumpServer(t *testing.T, raw []byte) *dumpServer {
	t.Helper()
	d := &dumpServer{raw: raw}
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest.json" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"browser_download_url": d.URL + "/dump.zip", "name": "dump-2026-12-22.zip",
				"size": len(raw), "created_at": "2026-12-22T21:03:41Z",
			})
			return
		}
		if d.refuse.Load() {
			_, _ = w.Write(raw)
			return
		}
		from, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Range"), "bytes="), "-"))
		if err != nil {
			http.Error(w, "Range", http.StatusBadRequest)
			return
		}
		if d.block != nil && from < len(raw)/2 {
			d.once.Do(func() { close(d.block) })
			<-r.Context().Done()
			return
		}
		body := raw[from:]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(raw)-1, len(raw)))
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusPartialContent)
		if n := int(d.chunk.Load()); n > 0 && n < len(body) {
			_, _ = w.Write(body[:n])
			d.sent.Add(int64(n))
			panic(http.ErrAbortHandler)
		}
		n, _ := w.Write(body)
		d.sent.Add(int64(n))
	}))
	t.Cleanup(d.Close)
	return d
}

func newTestService(t *testing.T, d *dumpServer) *Service {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "people.db"), nil, netx.NewHub())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.dumpIndex, s.dumpWait = d.URL+"/latest.json", time.Millisecond
	return s
}

func runImport(t *testing.T, s *Service) State {
	t.Helper()
	if err := s.StartImport(); err != nil {
		t.Fatal(err)
	}
	return waitImport(t, s)
}

func waitImport(t *testing.T, s *Service) State {
	t.Helper()
	for range 1000 {
		if st := s.State(); !st.Running {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("导入一直没结束")
	return State{}
}

func noLeftovers(t *testing.T, s *Service) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(s.path), "people.next.db*"))
	if len(left) > 0 {
		t.Errorf("留下了临时文件：%v", left)
	}
}

func TestImportKeepsAnimeAndMainJobsOnly(t *testing.T) {
	s := newTestService(t, newDumpServer(t, buildZip(t, 0)))
	st := runImport(t, s)
	if st.Error != "" || st.ImportedAt == "" || st.People != 4 || st.Works != 2 {
		t.Fatalf("状态不对：%+v", st)
	}
	noLeftovers(t, s)

	p, err := s.db.Person(10)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "种崎敦美" || len(p.Characters) != 1 || p.Characters[0].Name != "芙莉莲" || len(p.Characters[0].Works) != 2 {
		t.Errorf("%+v", p)
	}
	c, _ := s.db.Credits(400602)
	if len(c.Staff) != 2 || c.Staff[0].Name != "斎藤圭一郎" || !c.Staff[1].Company {
		t.Errorf("只该有主要职位：%+v", c.Staff)
	}
	if len(c.Cast) != 2 || len(c.Cast[0].Voices) != 1 || c.Cast[0].Voices[0].ID != 10 {
		t.Errorf("中配不该出现在作品页：%+v", c.Cast)
	}
	for _, id := range []int64{11, 32, 33} {
		if _, err := s.db.Person(id); err != ErrNotFound {
			t.Errorf("人物 %d 和动画的主要职位无关，不该收录：%v", id, err)
		}
	}
	if rows, _ := s.db.Search("tanezaki", 10); len(rows) != 1 {
		t.Errorf("别名应能搜到：%+v", rows)
	}
}

// 每发一段就断线，从断点接着下，结果和一次下完相同，也不重复下已有的部分。
func TestImportResumesAfterDrops(t *testing.T) {
	raw := buildZip(t, 20_000)
	whole := newTestService(t, newDumpServer(t, raw))
	runImport(t, whole)

	d := newDumpServer(t, raw)
	d.chunk.Store(int64(len(raw) / 12))
	s := newTestService(t, d)
	if st := runImport(t, s); st.Error != "" {
		t.Fatalf("应能续传：%+v", st)
	}
	a, _ := whole.db.Person(10)
	b, _ := s.db.Person(10)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("断线后结果不同：\n%+v\n%+v", a, b)
	}
	if got := d.sent.Load(); got > int64(len(raw))*2 {
		t.Errorf("包只有 %d 字节，却下了 %d", len(raw), got)
	}
}

func TestImportFailureAndCancelKeepOldData(t *testing.T) {
	d := newDumpServer(t, buildZip(t, 0))
	s := newTestService(t, d)
	runImport(t, s)
	check := func(when string) {
		t.Helper()
		if p, err := s.db.Person(10); err != nil || len(p.Characters) != 1 {
			t.Errorf("%s后旧数据应照常能查：%+v %v", when, p, err)
		}
		if st := s.State(); st.ImportedAt == "" {
			t.Errorf("%s后上次导入时间丢了", when)
		}
		noLeftovers(t, s)
	}

	d.refuse.Store(true)
	if st := runImport(t, s); st.Error == "" {
		t.Error("不支持断点下载时应报错")
	}
	check("失败")
	d.refuse.Store(false)

	// 压缩包内容坏了
	bad := bytes.Clone(d.raw)
	i := bytes.LastIndex(bad, []byte("person.jsonlines")) // 目录里的文件名
	bad[i-46+16] ^= 0xff                                  // CRC32
	s.dumpIndex = newDumpServer(t, bad).URL + "/latest.json"
	if st := runImport(t, s); st.Error == "" {
		t.Error("校验不对时应报错")
	}
	check("数据损坏")

	slow := newDumpServer(t, buildZip(t, 20_000))
	slow.block = make(chan struct{})
	s.dumpIndex = slow.URL + "/latest.json"
	if err := s.StartImport(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartImport(); err == nil {
		t.Error("正在导入时再点应报错")
	}
	<-slow.block
	s.CancelImport()
	if st := waitImport(t, s); st.Error != "" {
		t.Errorf("主动取消不算失败：%q", st.Error)
	}
	check("取消")
}

func TestImportGivesUpWithoutProgress(t *testing.T) {
	d := newDumpServer(t, buildZip(t, 0))
	s := newTestService(t, d)
	d.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest.json" {
			fmt.Fprintf(w, `{"browser_download_url":"%s/dump.zip","name":"x","size":%d}`, d.URL, len(d.raw))
			return
		}
		http.Error(w, "忙", http.StatusServiceUnavailable)
	})
	if st := runImport(t, s); st.Error == "" || st.ImportedAt != "" {
		t.Errorf("一直连不上应报错：%+v", st)
	}
}

// 重新导入时，之前从 bgm 取到的头像、封面要带过去；导入期间照常能查。
func TestReimportKeepsImagesAndServesReads(t *testing.T) {
	d := newDumpServer(t, buildZip(t, 5000))
	s := newTestService(t, d)
	runImport(t, s)
	err := s.db.SavePerson(PersonCredits{
		Person: PersonIn{ID: 10, Name: "種﨑敦美", Image: "https://lain.bgm.tv/p.jpg"},
		Voices: []PersonVoice{{
			Subject{ID: 2, Name: "第二期", Cover: "https://lain.bgm.tv/s.jpg"},
			Character{ID: 100, Name: "フリーレン", Image: "https://lain.bgm.tv/c.jpg"}, 1}},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartImport(); err != nil {
		t.Fatal(err)
	}
	for s.State().Running {
		if _, err := s.Search("a", 10); err != nil {
			t.Fatalf("导入期间查询失败：%v", err)
		}
	}
	if st := s.State(); st.Error != "" {
		t.Fatal(st.Error)
	}
	p, err := s.db.Person(10)
	if err != nil {
		t.Fatal(err)
	}
	if p.Image == "" || p.Characters[0].Image == "" || p.Characters[0].Works[0].Cover == "" {
		t.Errorf("图片丢了：%+v", p)
	}
	if len(p.Characters[0].Works) != 2 {
		t.Errorf("应恢复成数据包里的完整记录：%+v", p.Characters)
	}
	if _, err := os.Stat(s.path); err != nil {
		t.Error(err)
	}
}
