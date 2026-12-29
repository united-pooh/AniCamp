package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func (e *env) json(t *testing.T, method, path, body string, want int, out any) {
	t.Helper()
	resp, raw := e.do(t, method, path, strings.NewReader(body), "application/json")
	if resp.StatusCode != want {
		t.Fatalf("%s %s：HTTP %d，想要 %d：%s", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%v：%s", err, raw)
		}
	}
}

func TestPersonPageMarksLibraryWorks(t *testing.T) {
	e := newEnv(t)
	wid, err := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "库里的番", TitleOrig: "原名", AirDate: "2001-04-01", CoverURL: "https://lain.bgm.tv/pic/cover/l/500.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	e.json(t, "GET", "/api/v1/works/"+itoa(wid)+"/credits", "", 200, nil)

	var list struct {
		Imported bool
		People   []struct {
			ID   int64
			Name string
			Tags []string
		}
	}
	e.json(t, "GET", "/api/v1/people?q=青山", "", 200, &list)
	if list.Imported || len(list.People) != 1 || list.People[0].ID != 20 || list.People[0].Tags[0] != "声优" {
		t.Fatalf("%+v", list)
	}
	e.json(t, "GET", "/api/v1/people?q=%20", "", 400, nil)

	type work struct {
		BgmID, WorkID int64
		Title, Cover  string
	}
	var got struct {
		Name, NameOrig string
		Characters     []struct {
			Name  string
			Works []work
		}
		Works []work
	}
	e.json(t, "GET", "/api/v1/people/20", "", 200, &got)
	if got.Name != "青山吉能" || got.NameOrig != "青山" || len(got.Characters) != 2 {
		t.Fatalf("%+v", got)
	}
	first := got.Characters[0].Works[0]
	if first.WorkID != wid || first.Title != "库里的番" || !strings.HasSuffix(first.Cover, "/500.jpg") {
		t.Errorf("库里的作品应排在前面，用本地的名字和海报：%+v", got.Characters)
	}
	if out := got.Characters[1].Works[0]; out.WorkID != 0 || out.BgmID != 501 {
		t.Errorf("库外的作品不该有编号：%+v", out)
	}
	e.json(t, "GET", "/api/v1/people/999", "", 404, nil)
	e.json(t, "GET", "/api/v1/people/20/image", "", 404, nil)
}

func TestSubjectPreviewDoesNotTouchLibrary(t *testing.T) {
	e := newEnv(t)
	var sub struct {
		WorkID               int64
		Title, Summary, Date string
		Score                float64
		Episodes             int
	}
	e.json(t, "GET", "/api/v1/subjects/501", "", 200, &sub)
	if sub.Title != "库外的番" || sub.WorkID != 0 || sub.Score != 7.5 || sub.Episodes != 12 || strings.Contains(sub.Summary, "<br>") {
		t.Errorf("%+v", sub)
	}
	if ws, _ := e.st.ListWorks(store.WorkFilter{}); len(ws) != 0 {
		t.Fatalf("只看简介不该加进媒体库：%+v", ws)
	}
	e.json(t, "GET", "/api/v1/subjects/12345", "", 404, nil)

	wid, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 501, TitleCN: "库外的番"})
	var in struct{ WorkID int64 }
	e.json(t, "POST", "/api/v1/subjects/501/import", "", 200, &in)
	if in.WorkID != wid {
		t.Errorf("已经在库里时直接给出那一部：%+v", in)
	}
	e.json(t, "GET", "/api/v1/subjects/501", "", 200, &sub)
	if sub.WorkID != wid {
		t.Errorf("已经在库里时要标出来：%+v", sub)
	}
}

func TestSearchSubjects(t *testing.T) {
	e := newEnv(t)
	wid, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "库里的番"})
	var out struct {
		Subjects []struct {
			BgmID, WorkID int64
			Title, Cover  string
			Episodes      int
		}
	}
	e.json(t, "GET", "/api/v1/subjects?q=%E7%9A%84%E7%95%AA", "", 200, &out)
	if len(out.Subjects) != 2 {
		t.Fatalf("%+v", out)
	}
	if s := out.Subjects[0]; s.BgmID != 501 || s.WorkID != 0 || s.Title != "库外的番" || s.Episodes != 12 || s.Cover == "" {
		t.Errorf("库外的番：%+v", s)
	}
	if s := out.Subjects[1]; s.WorkID != wid {
		t.Errorf("已经在库里的要标出来：%+v", s)
	}
	e.json(t, "GET", "/api/v1/subjects?q=+", "", 400, nil)
	if ws, _ := e.st.ListWorks(store.WorkFilter{}); len(ws) != 1 {
		t.Errorf("只是搜索不该加进媒体库：%d 部", len(ws))
	}
}

func TestPeopleImportState(t *testing.T) {
	e := newEnv(t)
	var st struct {
		Running    bool
		ImportedAt string
	}
	e.json(t, "GET", "/api/v1/people/import", "", 200, &st)
	if st.Running || st.ImportedAt != "" {
		t.Errorf("%+v", st)
	}
	e.json(t, "DELETE", "/api/v1/people/import", "", http.StatusOK, nil)
}
