package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// 移出以后搜得到、能重新加入，加回来进度还在。
func TestRemoveAndReaddWork(t *testing.T) {
	e := newEnv(t)
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "库里的番"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1})
	_ = e.st.UpsertProgress(&store.Progress{UserID: 1, WorkID: w, EpisodeID: ep, PositionSec: 60, DurationSec: 1400})

	var list struct{ Works []struct{ ID int64 } }
	var found struct {
		Subjects []struct{ BgmID, WorkID int64 }
	}
	inLibrary := func() (listed, marked bool) {
		t.Helper()
		e.json(t, "GET", "/api/v1/works", "", http.StatusOK, &list)
		e.json(t, "GET", "/api/v1/subjects?q=x", "", http.StatusOK, &found)
		for _, s := range found.Subjects {
			marked = marked || s.BgmID == 500 && s.WorkID == w
		}
		return len(list.Works) == 1, marked
	}
	if a, b := inLibrary(); !a || !b {
		t.Fatalf("移出前：列表 %v，搜索 %v", a, b)
	}
	if op := e.send(t, "DELETE", fmt.Sprintf("/api/v1/works/%d", w), "", http.StatusOK); op.Msg != "移出媒体库" || attr(op, "work") != "库里的番" {
		t.Fatalf("操作日志 = %+v", op)
	}
	if a, b := inLibrary(); a || b {
		t.Fatalf("移出后：列表 %v，搜索 %v", a, b)
	}
	var got struct{ WorkID int64 }
	e.json(t, "POST", "/api/v1/subjects/500/import", "", http.StatusOK, &got)
	if a, b := inLibrary(); got.WorkID != w || !a || !b {
		t.Fatalf("重新加入 = %d（应为 %d）：列表 %v，搜索 %v", got.WorkID, w, a, b)
	}
	if p, _ := e.st.ProgressForWork(1, w); len(p) != 1 || p[0].PositionSec != 60 {
		t.Fatalf("进度 = %+v", p)
	}
	e.json(t, "DELETE", fmt.Sprintf("/api/v1/works/%d", w), "", http.StatusOK, nil)
	e.json(t, "POST", fmt.Sprintf("/api/v1/works/%d/restore", w), "", http.StatusOK, nil)
	if a, _ := inLibrary(); !a {
		t.Fatal("撤销没把它放回来")
	}
	e.json(t, "DELETE", "/api/v1/works/999", "", http.StatusNotFound, nil)
}

// 合并以后再导入同一个条目，去的是并入的那部；并错了能拆开重新加。
func TestMergeRemembersAndUnmerge(t *testing.T) {
	e := newEnv(t)
	from, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "并掉的"})
	into, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 501, TitleCN: "留下的"})
	e.json(t, "POST", fmt.Sprintf("/api/v1/works/%d/merge", from), fmt.Sprintf(`{"into":%d}`, into), http.StatusOK, nil)
	var got struct{ WorkID int64 }
	e.json(t, "POST", "/api/v1/subjects/500/import", "", http.StatusOK, &got)
	if got.WorkID != into {
		t.Fatalf("又导入成了 %d，应为 %d", got.WorkID, into)
	}
	_ = e.st.TouchReleases(into, "") // 刚查过，打开页面时不再去蜜柑
	var page struct {
		Merged []store.Merged
		Work   struct{ TitleCN string }
	}
	e.json(t, "GET", fmt.Sprintf("/api/v1/works/%d", into), "", http.StatusOK, &page)
	if len(page.Merged) != 1 || page.Merged[0].Title != "并掉的" || page.Work.TitleCN != "留下的" {
		t.Fatalf("作品页 = %+v", page)
	}
	path := fmt.Sprintf("/api/v1/works/%d/merged/500", into)
	e.json(t, "DELETE", path, "", http.StatusOK, &got)
	if w, err := e.st.GetWork(got.WorkID); err != nil || w.BgmSubjectID != 500 || w.ID == into {
		t.Fatalf("拆出来的 = %+v %v", w, err)
	}
	e.json(t, "DELETE", path, "", http.StatusNotFound, nil)
}
