package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
)

type taskDTO struct {
	store.Task
	LogicalName string `json:"logicalName"`
	FileCount   int    `json:"fileCount"`
}

func (s *Server) taskDTOs(list []store.Task) []taskDTO {
	counts, _ := s.st.FileCountsByTask()
	out := make([]taskDTO, 0, len(list))
	for _, t := range list {
		d := withLogicalName(t)
		d.FileCount = counts[t.ID]
		out = append(out, d)
	}
	return out
}

func (s *Server) taskDTO(t store.Task) taskDTO {
	counts, _ := s.st.FileCountsByTask()
	d := withLogicalName(t)
	d.FileCount = counts[t.ID]
	return d
}

// posterURL 用户换过海报就用换过的那张。
func posterURL(workID, custom int64, original string) string {
	if custom > 0 {
		return fmt.Sprintf("/api/v1/works/%d/image?kind=poster&v=%d", workID, custom)
	}
	return original
}

func withLogicalName(t store.Task) taskDTO {
	kind := archive.KindMain
	switch t.EpisodeType {
	case store.EpSP:
		kind = archive.KindSP
	case store.EpOP:
		kind = archive.KindOP
	case store.EpED:
		kind = archive.KindED
	case store.EpPV:
		kind = archive.KindPV
	}
	t.CoverURL = posterURL(t.WorkID, t.CoverCustom, t.CoverURL)
	season := archive.SeasonFromTitle(t.WorkTitle)
	return taskDTO{Task: t, LogicalName: archive.LogicalName(t.WorkTitle, season, kind, t.EpisodeNo)}
}

// ---- D2 / D6 任务 ----

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListVisibleTasks(r.URL.Query().Get("status"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := s.taskDTOs(list)
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req tasks.CreateRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if req.WorkID == 0 || req.EpisodeID == 0 || req.ReleaseID == 0 {
		writeErr(w, http.StatusBadRequest, "缺少作品 / 剧集 / 版本")
		return
	}
	note(r, s.episodeAttrs(req.EpisodeID)...)
	if rel, err := s.st.GetRelease(req.ReleaseID); err == nil {
		note(r, "release", firstNonEmpty(rel.Title, rel.Subgroup))
	}
	t, err := s.tasks.Create(r.Context(), req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.taskDTO(*t))
}

// handleCreateTasks 一次建好一批任务（批量下载）；单条失败不影响其他的。
func (s *Server) handleCreateTasks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkID int64 `json:"workId"`
		Items  []struct {
			EpisodeID int64 `json:"episodeId"`
			ReleaseID int64 `json:"releaseId"`
		} `json:"items"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if req.WorkID == 0 || len(req.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "没有要下载的剧集")
		return
	}
	note(r, "work", s.workName(req.WorkID), "episodes", len(req.Items))
	var res struct {
		Created int    `json:"created"`
		Failed  int    `json:"failed"`
		Error   string `json:"error"` // 第一条失败的原因
	}
	for _, it := range req.Items {
		_, err := s.tasks.Create(r.Context(), tasks.CreateRequest{WorkID: req.WorkID, EpisodeID: it.EpisodeID, ReleaseID: it.ReleaseID})
		if err == nil {
			res.Created++
			continue
		}
		res.Failed++
		if res.Error == "" {
			res.Error = err.Error()
		}
	}
	note(r, "created", res.Created)
	if res.Failed > 0 {
		note(r, "failed", res.Failed, "err", res.Error)
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleTaskOp(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "id 无效")
			return
		}
		switch op {
		case "pause":
			err = s.tasks.Pause(r.Context(), id)
		case "resume":
			err = s.tasks.Resume(r.Context(), id)
		case "retry":
			err = s.tasks.Retry(r.Context(), id)
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		t, err := s.st.GetTask(id)
		if err != nil {
			writeErr(w, http.StatusNotFound, "任务不存在")
			return
		}
		writeJSON(w, http.StatusOK, s.taskDTO(*t))
	}
}

var bulkNames = map[string]string{
	"pause": "批量暂停下载", "resume": "批量继续下载", "retry": "批量重试下载",
	"dismiss": "批量移出任务列表", "delete": "批量删除下载任务和文件",
}

// handleBulkTasks 对选中的一批任务做同一个操作；状态对不上的跳过，单条失败不影响其他的。
func (s *Server) handleBulkTasks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op  string  `json:"op"`
		IDs []int64 `json:"ids"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if len(req.IDs) == 0 {
		writeErr(w, http.StatusBadRequest, "没有选中任务")
		return
	}
	if name := bulkNames[req.Op]; name != "" {
		renameOp(r, name)
	}
	note(r, "tasks", s.taskNames(req.IDs))
	// 做到一半关掉页面也要做完：下载器那边的删除被取消的话，种子会留在下载器里没人管
	res, err := s.tasks.Bulk(context.WithoutCancel(r.Context()), req.Op, req.IDs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	note(r, "done", res.Done, "skipped", res.Skipped)
	if res.Failed > 0 {
		note(r, "failed", res.Failed, "err", res.Error)
	}
	writeJSON(w, http.StatusOK, res)
}

// 日志里最多写出几个任务名
const maxLoggedTasks = 10

func (s *Server) taskNames(ids []int64) string {
	var names []string
	for _, id := range ids[:min(len(ids), maxLoggedTasks)] {
		if t, err := s.st.GetTask(id); err == nil {
			names = append(names, withLogicalName(*t).LogicalName)
		}
	}
	out := strings.Join(names, "、")
	if len(ids) > maxLoggedTasks {
		out += fmt.Sprintf(" 等 %d 个", len(ids))
	}
	return out
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	deleteFiles := r.URL.Query().Get("deleteFiles") == "true"
	note(r, "deleteFiles", deleteFiles)
	if deleteFiles {
		err = s.tasks.Remove(r.Context(), id, true)
	} else {
		err = s.tasks.Dismiss(r.Context(), id)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 播放页需要的上下文 ----

type nextEpisode struct {
	EpisodeID int64  `json:"episodeId"`
	FileID    int64  `json:"fileId"`
	Label     string `json:"label"`
	Title     string `json:"title"`
}

func (s *Server) handleFileInfo(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	f, err := s.st.GetFile(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "文件不存在")
		return
	}
	work, err := s.st.GetWork(f.WorkID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	decorated := s.decorate(u.ID, []store.Work{*work})[0]

	var ep *store.Episode
	if f.EpisodeID > 0 {
		ep, _ = s.st.GetEpisode(f.EpisodeID)
	}
	all, _ := s.st.ListFilesByEpisode(f.EpisodeID)
	versions := []store.File{}
	subs := []store.File{}
	for _, v := range all {
		if v.Role == "sub" {
			// 外挂字幕只配同一个任务（同一版本）下载下来的那些；自己放进来的没有任务，按文件名配
			if v.TaskID == f.TaskID && (v.TaskID != 0 || namedAlike(f, v, all)) {
				subs = append(subs, v)
			}
			continue
		}
		versions = append(versions, v)
	}

	var progress *store.Progress
	if list, err := s.st.ProgressForWork(u.ID, work.ID); err == nil {
		for i := range list {
			if list[i].EpisodeID == f.EpisodeID {
				p := list[i]
				progress = &p
				break
			}
		}
	}

	// 下一集：同作品里排序在当前集之后、且已有文件的那一集。
	var next *nextEpisode
	if ep != nil {
		eps, _ := s.st.ListEpisodes(work.ID)
		for _, e := range eps {
			if e.Type != store.EpMain || e.Sort <= ep.Sort {
				continue
			}
			files, _ := s.st.ListFilesByEpisode(e.ID)
			var nextFile int64
			for _, nf := range files {
				if nf.Role == store.RoleMain {
					nextFile = nf.ID
					break
				}
			}
			if nextFile == 0 {
				continue
			}
			next = &nextEpisode{
				EpisodeID: e.ID, FileID: nextFile,
				Label: fmt.Sprintf("E%02d", int(e.EpNo)), Title: e.Title,
			}
			break
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"file":     f,
		"work":     decorated,
		"episode":  ep,
		"versions": versions,
		"progress": progress,
		"next":     next,
		"subFiles": subs,
		"autoSkip": s.loadSettings().AutoSkip,
	})
}

// namedAlike 判断字幕是不是配这个视频的：同一集有几个视频时，配名字对得上的；都对不上，配同一个目录里的；
// 单独放在别的目录里（Subs/）的看不出配哪个，都配上。
func namedAlike(video *store.File, sub store.File, all []store.File) bool {
	fit := func(v store.File) int {
		stem := strings.TrimSuffix(path.Base(v.Path), path.Ext(v.Path))
		switch {
		case path.Dir(v.Path) != path.Dir(sub.Path):
			return 0
		case strings.HasPrefix(path.Base(sub.Path), stem):
			return 2
		}
		return 1
	}
	for _, v := range all {
		if v.Role != store.RoleSub && v.TaskID == 0 && fit(v) > fit(*video) {
			return false
		}
	}
	return true
}

// ---- E1 播放（直放）----

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	_, full, code, err := s.filePath(id)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}

	fh, err := os.Open(full)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	// 以实际字节为准判定类型：种子里的扩展名不一定可信（假下载器写的是 mp4 内容）。
	head := make([]byte, 512)
	n, _ := fh.Read(head)
	ct := http.DetectContentType(head[:n])
	if !strings.HasPrefix(ct, "video/") {
		ct = contentTypeByExt(filepath.Ext(full))
	}
	w.Header().Set("Content-Type", ct)
	// ServeContent 自带 Range 支持，浏览器可拖动进度；已设置的 Content-Type 会被沿用。
	if _, err := fh.Seek(0, io.SeekStart); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.ServeContent(w, r, filepath.Base(full), info.ModTime(), fh)
}

func contentTypeByExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".mkv":
		return "video/x-matroska"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".avi":
		return "video/x-msvideo"
	case ".ts":
		return "video/mp2t"
	case ".mov":
		return "video/quicktime"
	default:
		return "video/mp4"
	}
}

// ---- E3 进度 ----

type progressReq struct {
	WorkID      int64   `json:"workId"`
	EpisodeID   int64   `json:"episodeId"`
	FileID      int64   `json:"fileId"`
	PositionSec float64 `json:"positionSec"`
	DurationSec float64 `json:"durationSec"`
	Finished    bool    `json:"finished"`
}

func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req progressReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if req.WorkID == 0 || req.EpisodeID == 0 {
		writeErr(w, http.StatusBadRequest, "缺少作品或剧集")
		return
	}
	before := s.episodeFinished(u.ID, req.WorkID, req.EpisodeID)
	p := store.Progress{
		UserID: u.ID, WorkID: req.WorkID, EpisodeID: req.EpisodeID, FileID: req.FileID,
		PositionSec: req.PositionSec, DurationSec: req.DurationSec, Finished: req.Finished,
	}
	if err := s.st.For(store.Doing(r.Context(), "播放")).UpsertProgress(&p); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Finished && !before {
		logEvent(r, "看完", s.episodeAttrs(req.EpisodeID)...)
		s.pushEpisode(req.WorkID, req.EpisodeID, true)
	}
	auto := s.autoCollection(r, req.WorkID, req.PositionSec > 0 || req.Finished)
	cover := ""
	if ep, err := s.st.GetEpisode(req.EpisodeID); err == nil {
		files, _ := s.st.ListFilesByEpisode(ep.ID)
		cover = episodeCover(*ep, files, &p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "autoCollection": auto, "coverUrl": cover})
}

func (s *Server) episodeFinished(userID, workID, episodeID int64) bool {
	list, _ := s.st.ProgressForWork(userID, workID)
	for _, p := range list {
		if p.EpisodeID == episodeID {
			return p.Finished
		}
	}
	return false
}

func (s *Server) pushEpisode(workID, episodeID int64, finished bool) {
	work, err := s.st.GetWork(workID)
	if err != nil {
		return
	}
	ep, err := s.st.GetEpisode(episodeID)
	if err != nil {
		return
	}
	s.account.PushEpisode(work, ep, finished)
}

func (s *Server) handleMarkProgress(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req struct {
		WorkID    int64 `json:"workId"`
		EpisodeID int64 `json:"episodeId"`
		Finished  bool  `json:"finished"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !req.Finished {
		renameOp(r, "标记为未看")
	}
	note(r, s.episodeAttrs(req.EpisodeID)...)
	if err := s.st.For(r.Context()).SetFinished(u.ID, req.WorkID, req.EpisodeID, req.Finished); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.pushEpisode(req.WorkID, req.EpisodeID, req.Finished)
	auto := s.autoCollection(r, req.WorkID, false)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "autoCollection": auto})
}

func (s *Server) handleResetProgress(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req struct {
		WorkID    int64 `json:"workId"`
		EpisodeID int64 `json:"episodeId"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	note(r, s.episodeAttrs(req.EpisodeID)...)
	if err := s.st.For(r.Context()).ResetProgress(u.ID, req.WorkID, req.EpisodeID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleContinue(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	items, err := s.st.ContinueWatching(u.ID, 12)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.ContinueItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// ---- 演示数据清理 ----

func (s *Server) handleLibraryReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil || !req.Confirm {
		writeErr(w, http.StatusBadRequest, "需要 confirm=true")
		return
	}
	if _, err := library.Check(s.st); err != nil && !errors.Is(err, store.ErrNoArchiveRoot) {
		s.writeLibraryErr(w, err)
		return
	}
	b, err := s.backups.Create(backup.Reset) // 进度清掉就没了，先留一份；留不成就不清
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "没有清空："+err.Error())
		return
	}
	note(r, "backup", b.Name)
	removed, err := s.tasks.Clear(r.Context())
	note(r, "removedTasks", removed)
	if err != nil {
		s.writeLibraryErr(w, err)
		return
	}
	if err := s.st.For(r.Context()).DeleteAllProgress(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removedTasks": removed})
}
