package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// 清空下载与进度：先自动备份，视频进回收站，能全部恢复；再清空回收站才真的没了。
func TestResetKeepsBackupAndTrash(t *testing.T) {
	e := newEnv(t)
	root, _ := e.st.ArchiveRoot()
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	video := filepath.Join(root, "某番", "01.mkv")
	if err := os.MkdirAll(filepath.Dir(video), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(video, []byte("视频"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, _ := e.st.InsertFile(&store.File{WorkID: w, EpisodeID: ep, Role: store.RoleMain, Path: "某番/01.mkv", SizeBytes: 6})
	_ = e.st.UpsertProgress(&store.Progress{UserID: 1, WorkID: w, EpisodeID: ep, PositionSec: 60, DurationSec: 1400})

	e.json(t, "POST", "/api/v1/library/reset", `{"confirm":true}`, http.StatusOK, nil)
	var backups struct{ Backups []struct{ Kind string } }
	e.json(t, "GET", "/api/v1/backups", "", http.StatusOK, &backups)
	if len(backups.Backups) != 1 || backups.Backups[0].Kind != "reset" {
		t.Fatalf("清空前的备份 = %+v", backups)
	}
	var trash struct {
		Files []struct {
			ID        int64
			WorkTitle string
		}
		KeepDays int
	}
	e.json(t, "GET", "/api/v1/trash", "", http.StatusOK, &trash)
	if len(trash.Files) != 1 || trash.Files[0].ID != id || trash.Files[0].WorkTitle != "某番" || trash.KeepDays != 30 {
		t.Fatalf("回收站 = %+v", trash)
	}
	if n, _ := e.st.CountFiles(); n != 0 {
		t.Fatalf("库里还有 %d 个", n)
	}

	restore := fmt.Sprintf(`{"ids":[%d]}`, id)
	if op := e.send(t, "POST", "/api/v1/trash/restore", restore, http.StatusOK); attr(op, "restored") != "1" {
		t.Fatalf("操作日志 = %+v", op)
	}
	if _, err := os.Stat(video); err != nil {
		t.Fatalf("没恢复：%v", err)
	}

	var removed struct{ Trashed []int64 }
	e.json(t, "DELETE", fmt.Sprintf("/api/v1/works/%d?files=true", w), "", http.StatusOK, &removed)
	if len(removed.Trashed) != 1 || removed.Trashed[0] != id {
		t.Fatalf("连视频一起移出 = %+v", removed)
	}
	if op := e.send(t, "DELETE", "/api/v1/trash", "", http.StatusOK); attr(op, "files") != "1" {
		t.Fatalf("操作日志 = %+v", op)
	}
	e.json(t, "GET", "/api/v1/trash", "", http.StatusOK, &trash)
	if len(trash.Files) != 0 {
		t.Fatalf("清空后还有 %+v", trash)
	}
	e.json(t, "POST", "/api/v1/trash/restore", restore, http.StatusOK, nil)
}

// 备份存不下来就不清空。
func TestResetStopsWithoutBackup(t *testing.T) {
	e := newEnv(t)
	root, _ := e.st.ArchiveRoot()
	w, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番"})
	ep, _ := e.st.UpsertEpisode(&store.Episode{WorkID: w, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	_ = e.st.UpsertProgress(&store.Progress{UserID: 1, WorkID: w, EpisodeID: ep, PositionSec: 60, DurationSec: 1400})
	if err := os.WriteFile(filepath.Join(root, "backups"), []byte("占着位置"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.json(t, "POST", "/api/v1/library/reset", `{"confirm":true}`, http.StatusInternalServerError, nil)
	if p, _ := e.st.ProgressForWork(1, w); len(p) != 1 {
		t.Fatal("备份没成，进度却清掉了")
	}
}
