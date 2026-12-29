// Package tasks 负责任务生命周期（D2）：创建（此时定归档路径）→ 进行中 → 完成入库。
//
// 完成时做三件事：按资源角色分流（C4）、写索引（C3）、把文件绑到章节（B4）。
// 任何文件都不改名、不搬移。
package tasks

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

const hashSizeCap = 64 << 20

// listGrace 是刚交出去的任务在下载器里还查不到时的等待时间：qBittorrent 自己去下种子文件，下完才列出任务。
const listGrace = 2 * time.Minute

// resubmitEvery 是隔多久看一次还有没有没交给下载器的任务。
const resubmitEvery = time.Minute

type Service struct {
	st  *store.Store
	reg *downloader.Registry

	// DefaultDownloader 返回设置里选中的下载器；请求没指定下载器时用它，nil 或空串退回演示下载器。
	DefaultDownloader func() string

	// Preparse 经数据源客户端拉 .torrent 取文件清单与 infohash（D3 种子内容预解析）；nil 时按单集合成。
	Preparse func(ctx context.Context, torrentURL string) (files []string, infohash string, err error)

	releaseLocks sync.Map // 版本 id → *sync.Mutex
	wake         chan struct{}
	now          func() time.Time
}

func New(st *store.Store, reg *downloader.Registry) *Service {
	return &Service{st: st, reg: reg, wake: make(chan struct{}, 1), now: time.Now}
}

type CreateRequest struct {
	WorkID     int64    `json:"workId"`
	EpisodeID  int64    `json:"episodeId"`
	ReleaseID  int64    `json:"releaseId"`
	Downloader string   `json:"downloader"`
	Collection bool     `json:"collection"`
	Files      []string `json:"files"` // 合集清单（相对路径）；留空则按单集合成
}

// Start 启动后台轮询，并把等待中的任务逐个交给下载器（包括上次退出前没来得及交的）。
func (s *Service) Start(ctx context.Context) {
	go func() {
		for {
			if err := s.SubmitPending(ctx); err != nil && ctx.Err() == nil {
				logx.L("tasks").Warn("读取待提交任务失败", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			case <-time.After(resubmitEvery): // 归档目录没挂上时留着没交的
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.Tick(ctx)
			}
		}
	}()
}

// lockRelease 让同一个版本的下发排队，不同版本互不影响。
func (s *Service) lockRelease(id int64) (unlock func()) {
	v, _ := s.releaseLocks.LoadOrStore(id, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}

// lockTask 取出任务并锁住它的版本，避免和正在进行的提交互相覆盖。
func (s *Service) lockTask(id int64) (t *store.Task, unlock func(), err error) {
	if t, err = s.st.GetTask(id); err != nil {
		return nil, nil, err
	}
	unlock = s.lockRelease(t.ReleaseID)
	if t, err = s.st.GetTask(id); err != nil {
		unlock()
		return nil, nil, err
	}
	return t, unlock, nil
}

func (s *Service) wakeSubmit() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Create 建任务就返回，由后台交给下载器；下载器慢或连不上都不影响这里。
// 归档路径在这里算死（§6 归档前置），之后不再搬移。
// 同一个版本已经在下载（含等待、暂停）时返回那个任务；上次失败的接着用原来那条。
func (s *Service) Create(ctx context.Context, req CreateRequest) (*store.Task, error) {
	work, err := s.st.GetWork(req.WorkID)
	if err != nil {
		return nil, err
	}
	ep, err := s.st.GetEpisode(req.EpisodeID)
	if err != nil {
		return nil, err
	}
	rel, err := s.st.GetRelease(req.ReleaseID)
	if err != nil {
		return nil, err
	}
	if rel.EpisodeID != ep.ID {
		return nil, fmt.Errorf("版本与剧集不匹配")
	}

	defer s.lockRelease(rel.ID)()
	prev, err := s.st.TaskForRelease(rel.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if prev != nil {
		switch downloader.Status(prev.Status) {
		case downloader.StatusWaiting, downloader.StatusDownloading, downloader.StatusPaused:
			logx.L("tasks").Info("已在下载，不重复下发", "taskId", prev.ID, "work", work.TitleCN, "ep", ep.EpNo)
			return prev, nil
		}
	}

	name := req.Downloader
	if name == "" && s.DefaultDownloader != nil {
		name = s.DefaultDownloader()
	}
	if name == "" {
		name = "fake"
	}
	if _, err := s.reg.Get(name); err != nil {
		return nil, err
	}

	root, err := s.st.ArchiveRoot()
	if err != nil {
		return nil, err
	}
	// 目录名用 bgm 中文主名（D24），不用手动改过的显示名。
	dir, err := s.st.ClaimWorkDir(work.ID, archive.WorkDir(work.SeriesName, work.TitleAuto))
	if err != nil {
		return nil, err
	}

	t := &store.Task{
		WorkID: work.ID, EpisodeID: ep.ID, ReleaseID: rel.ID, Downloader: name, SavePath: archive.Abs(root, dir),
		Status: string(downloader.StatusWaiting), Files: req.Files, IsCollection: req.Collection || rel.Pack,
	}
	if prev != nil && prev.Status == string(downloader.StatusFailed) {
		t.ID = prev.ID
		err = s.st.RequeueTask(t)
	} else {
		t.ID, err = s.st.InsertTask(t)
	}
	if err != nil {
		return nil, err
	}
	s.wakeSubmit()

	// D4：字幕组偏好记为作品级（一部番记住其字幕组）。
	if rel.Subgroup != "" && rel.Subgroup != work.SubgroupPref {
		_ = s.st.SetSubgroupPref(work.ID, rel.Subgroup)
	}
	logx.L("tasks").Info("任务已创建", "taskId", t.ID, "work", work.TitleCN, "ep", ep.EpNo,
		"subgroup", rel.Subgroup, "downloader", name, "collection", t.IsCollection)
	return s.st.GetTask(t.ID)
}

// SubmitPending 把等待中的任务按顺序交给下载器。
func (s *Service) SubmitPending(ctx context.Context) error {
	list, err := s.st.PendingTasks()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	if _, err := library.Check(s.st); err != nil {
		for _, t := range list { // 先不交，免得下到系统盘里；目录回来了再交
			if t.Error != err.Error() {
				t.Error = err.Error()
				if err := s.st.UpdateTaskState(&t); err != nil {
					return err
				}
			}
		}
		return nil
	}
	ctx, span := trace.Start(ctx, "提交等待中的任务", "tasks", len(list))
	defer span.Finish()
	// 种子清单要去外网取，几个一起取；交给下载器仍按顺序，排队次序才和选的一样
	parsed := make([]chan torrentInfo, len(list))
	for i := range list {
		parsed[i] = make(chan torrentInfo, 1)
	}
	go func() {
		slots := make(chan struct{}, preparseParallel)
		for i, t := range list {
			slots <- struct{}{}
			go func() {
				defer func() { <-slots }()
				parsed[i] <- s.preparse(ctx, &t)
			}()
		}
	}()
	for i, t := range list {
		info := <-parsed[i]
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.submit(ctx, t.ID, info)
	}
	return nil
}

// 同时向发布站取几个种子
const preparseParallel = 4

type torrentInfo struct {
	files []string
	hash  string
}

// preparse 取种子里的文件清单和 infohash；取不到（或本来就不缺）时返回空的。
func (s *Service) preparse(ctx context.Context, t *store.Task) torrentInfo {
	rel, err := s.st.GetRelease(t.ReleaseID)
	if err != nil || ctx.Err() != nil || rel.TorrentURL == "" || s.Preparse == nil || (len(t.Files) > 0 && rel.Infohash != "") {
		return torrentInfo{}
	}
	files, hash, err := s.Preparse(ctx, rel.TorrentURL)
	if err != nil {
		return torrentInfo{}
	}
	return torrentInfo{files, hash}
}

func (s *Service) submit(ctx context.Context, id int64, info torrentInfo) {
	t, unlock, err := s.lockTask(id)
	if err != nil {
		return // 排队时被删掉了
	}
	defer unlock()
	if t.Status != string(downloader.StatusWaiting) || t.ExternalID != "" {
		return
	}
	ctx, span := trace.Start(ctx, "交给下载器", "taskId", id)
	defer span.Finish()
	if err = s.send(ctx, t, info); err == nil {
		err = s.st.MarkTaskSubmitted(t)
	} else if ctx.Err() != nil {
		return // 正在退出：留着，下次启动接着交
	}
	if err != nil {
		t.Status = string(downloader.StatusFailed)
		t.Error = err.Error()
		_ = s.st.UpdateTaskState(t)
		logx.L("tasks").Warn("提交到下载器失败", "taskId", t.ID, "downloader", t.Downloader, "err", err)
	}
}

// send 交给下载器，结果写回 t。
func (s *Service) send(ctx context.Context, t *store.Task, info torrentInfo) error {
	work, err := s.st.GetWork(t.WorkID)
	if err != nil {
		return err
	}
	ep, err := s.st.GetEpisode(t.EpisodeID)
	if err != nil {
		return err
	}
	rel, err := s.st.GetRelease(t.ReleaseID)
	if err != nil {
		return err
	}
	adapter, err := s.reg.Get(t.Downloader)
	if err != nil {
		return err
	}
	infohash := rel.Infohash
	if infohash == "" {
		// 自定义 RSS 的种子链接常常不带 infohash；有了它下载器才能立刻定位任务
		infohash = info.hash
	}
	if len(t.Files) == 0 {
		t.Files = info.files
	}
	if len(t.Files) == 0 {
		t.Files = []string{SynthFileName(work, ep, rel)}
	}
	t.IsCollection = t.IsCollection || archive.IsCollection(archive.ClassifyAll(t.Files))
	t.ExternalID, err = adapter.Add(ctx, downloader.AddRequest{
		Name:       fmt.Sprintf("%s - %s", work.TitleCN, releaseLabel(ep, rel)),
		SavePath:   t.SavePath,
		Magnet:     rel.Magnet,
		TorrentURL: rel.TorrentURL,
		Infohash:   infohash,
		Category:   "anicamp",
		Files:      t.Files,
	})
	return err
}

// SynthFileName 为单集任务合成一个符合发布惯例的文件名（种子里的原始名）。
func SynthFileName(work *store.Work, ep *store.Episode, rel *store.Release) string {
	season := archive.SeasonFromTitle(work.TitleRomaji, work.TitleCN, work.TitleOrig)
	title := work.TitleRomaji
	if title == "" {
		title = work.TitleCN
	}
	res := rel.Resolution
	if res == "" {
		res = "1080p"
	}
	switch {
	case ep.Type == store.EpSP:
		return fmt.Sprintf("[%s] %s - SP%02d [%s].mkv", rel.Subgroup, title, int(ep.EpNo), res)
	case ep.Type == store.EpOP:
		return fmt.Sprintf("[%s] %s - NCOP [%s].mkv", rel.Subgroup, title, res)
	case ep.Type == store.EpED:
		return fmt.Sprintf("[%s] %s - NCED [%s].mkv", rel.Subgroup, title, res)
	case ep.Type == store.EpPV:
		return fmt.Sprintf("[%s] %s - PV%02d [%s].mkv", rel.Subgroup, title, int(ep.EpNo), res)
	default:
		return fmt.Sprintf("[%s] %s - S%02dE%02d [%s].mkv", rel.Subgroup, title, season, int(ep.EpNo), res)
	}
}

// PackRange 是合集的集数范围说明：「第 1–12 话合集」；标题里没写范围时就叫「合集」。
func PackRange(rel *store.Release) string {
	if rel.EpTo > rel.EpFrom {
		return fmt.Sprintf("第 %g–%g 话合集", rel.EpFrom, rel.EpTo)
	}
	return "合集"
}

func releaseLabel(ep *store.Episode, rel *store.Release) string {
	if rel.Pack {
		return fmt.Sprintf("%s · %s %s", PackRange(rel), rel.Subgroup, rel.Resolution)
	}
	kind := "E"
	switch ep.Type {
	case store.EpSP:
		kind = "SP"
	case store.EpOP:
		kind = "OP"
	case store.EpED:
		kind = "ED"
	case store.EpPV:
		kind = "PV"
	}
	return fmt.Sprintf("%s%02d · %s %s", kind, int(ep.EpNo), rel.Subgroup, rel.Resolution)
}

// Tick 轮询进行中的任务；完成即入库。
func (s *Service) Tick(ctx context.Context) error {
	active, err := s.st.ActiveTasks()
	if err != nil {
		return err
	}
	for i := range active {
		t := active[i]
		if t.Status == string(downloader.StatusPaused) || t.ExternalID == "" {
			continue
		}
		adapter, err := s.reg.Get(t.Downloader)
		if err != nil {
			t.Status = string(downloader.StatusFailed)
			t.Error = err.Error()
			_ = s.st.UpdateTaskState(&t)
			logx.L("tasks").Warn("下载失败", "taskId", t.ID, "downloader", t.Downloader, "err", err)
			continue
		}
		remote, err := adapter.Get(ctx, t.ExternalID)
		if errors.Is(err, downloader.ErrNotFound) && t.Status == string(downloader.StatusWaiting) &&
			s.now().Sub(t.UpdatedAt) < listGrace {
			continue
		}
		if err != nil {
			t.Status = string(downloader.StatusFailed)
			t.Error = "下载器中已无此任务：" + err.Error()
			_ = s.st.UpdateTaskState(&t)
			logx.L("tasks").Warn("下载失败", "taskId", t.ID, "downloader", t.Downloader, "err", t.Error)
			continue
		}
		if remote.Status == downloader.StatusCompleted {
			s.finish(ctx, t.ID, remote, adapter)
			continue
		}
		prev := t.Status
		t.Status = string(remote.Status)
		apply(&t, remote)
		if err := s.st.UpdateTaskState(&t); err != nil {
			return err
		}
		if remote.Status != downloader.Status(prev) && remote.Status == downloader.StatusFailed {
			logx.L("tasks").Warn("下载失败", "taskId", t.ID, "downloader", t.Downloader, "err", remote.Error)
		}
	}
	return nil
}

func apply(t *store.Task, remote *downloader.Task) {
	t.Progress = remote.Progress
	t.SpeedBps = remote.SpeedBps
	t.DownloadedBytes = remote.DownloadedBytes
	t.TotalBytes = remote.TotalBytes
	t.Error = remote.Error
}

// finish 把下完的任务入库。入库成功才写成「完成」：中途断电、重启或归档目录没挂上，任务还是「下载中」，下次轮询接着入库。
func (s *Service) finish(ctx context.Context, id int64, remote *downloader.Task, adapter downloader.Adapter) {
	t, unlock, err := s.lockTask(id)
	if err != nil {
		return // 刚被删掉
	}
	defer unlock()
	if t.Status != string(downloader.StatusWaiting) && t.Status != string(downloader.StatusDownloading) {
		return // 刚被暂停或移出列表
	}
	apply(t, remote)
	err = s.index(ctx, t, adapter)
	if ctx.Err() != nil {
		return // 正在退出，下次启动接着入库
	}
	if errors.Is(err, library.ErrOffline) {
		t.Status = string(downloader.StatusDownloading)
		t.Error = err.Error() // 目录回来了再入库
	} else if err != nil {
		t.Status = string(downloader.StatusFailed)
		t.Error = "入库失败：" + err.Error()
		logx.L("tasks").Warn("入库失败", "taskId", t.ID, "err", err)
	} else {
		t.Status = string(downloader.StatusCompleted)
		logx.L("tasks").Info("下载完成并入库", "taskId", t.ID, "savePath", t.SavePath)
	}
	if err := s.st.UpdateTaskState(t); err != nil {
		logx.L("tasks").Warn("任务状态写不进去", "taskId", t.ID, "err", err)
	}
}

func (s *Service) index(ctx context.Context, t *store.Task, adapter downloader.Adapter) error {
	work, err := s.st.GetWork(t.WorkID)
	if err != nil {
		return err
	}
	files, err := adapter.Files(ctx, t.ExternalID)
	if err != nil {
		return err
	}
	episodes, err := s.st.ListEpisodes(work.ID)
	if err != nil {
		return err
	}
	existing, err := s.st.ListFilesByWork(work.ID)
	if err != nil {
		return err
	}
	root, err := library.Check(s.st)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, f := range existing {
		seen[f.Path] = true
	}

	season := archive.SeasonFromTitle(work.TitleRomaji, work.TitleCN, work.TitleOrig)
	found, missing := 0, 0
	for _, c := range archive.ClassifyAll(files) {
		if c.Role == "ignored" {
			continue // C6：不入库、不展示，文件留在原地
		}
		full := archive.Abs(t.SavePath, c.RelPath)
		path := archive.Rel(root, full)
		if seen[path] {
			found++
			continue
		}
		size, hash, err := statAndHash(full)
		if errors.Is(err, fs.ErrNotExist) {
			missing++ // 合集里没勾选下载的，或者两边的目录对不上
			continue
		}
		if err != nil {
			return err
		}
		found++
		// NCOP/NCED 这类没写编号的附加内容按 1 号算，避免出现 OP00。
		epNo := c.EpisodeNo
		if epNo == 0 && c.Role != "main" && c.Role != "sub" {
			epNo = 1
		}
		epID, err := s.resolveEpisode(work, episodes, t, c, epNo)
		if err != nil {
			return err
		}
		kind := c.Kind
		if kind == archive.KindOther {
			kind = archive.KindMain
		}
		// 标准名用绑定到的那一集的集号（不是文件名里可能是绝对集数的那个）
		logicalNo := epNo
		if epID > 0 {
			if e, err := s.st.GetEpisode(epID); err == nil && e.EpNo > 0 {
				logicalNo = e.EpNo
			}
		}
		logical := archive.LogicalName(work.TitleCN, season, kind, logicalNo)
		if c.Role == "sub" {
			logical += " · 字幕"
		}
		if _, err := s.st.InsertFile(&store.File{
			WorkID: work.ID, EpisodeID: epID, ReleaseID: t.ReleaseID,
			Role: c.Role, Path: path,
			LogicalName: logical,
			SizeBytes:   size, Hash: hash, TaskID: t.ID,
		}); err != nil {
			return err
		}
		// 新建的章节要参与后续匹配
		if epID > 0 {
			if e, err := s.st.GetEpisode(epID); err == nil {
				episodes = append(episodes, *e)
			}
		}
	}
	if found == 0 && missing > 0 {
		return fmt.Errorf("在 %s 里找不到下载好的文件，看看下载器和 AniCamp 用的是不是同一个目录", t.SavePath)
	}
	return nil
}

// resolveEpisode 把一条文件绑到章节；找不到就按文件登记一个章节（B4）。
func (s *Service) resolveEpisode(work *store.Work, episodes []store.Episode, t *store.Task, c archive.Classified, epNo float64) (int64, error) {
	wantType := store.EpMain
	switch c.Role {
	case "sp":
		wantType = store.EpSP
	case "extra":
		wantType = store.EpExtra
		switch c.Kind {
		case archive.KindOP:
			wantType = store.EpOP
		case archive.KindED:
			wantType = store.EpED
		case archive.KindPV:
			wantType = store.EpPV
		}
	}

	// 单集任务：正片 / 字幕直接绑到下发时选的那一集。文件名里的集号可能是跨季的绝对集数（第三季第 1 集写成 49），不能拿来找集。
	if (c.Role == "main" || c.Role == "sub") && !t.IsCollection && t.EpisodeID > 0 {
		return t.EpisodeID, nil
	}
	if epNo > 0 {
		for _, e := range episodes {
			if e.Type == wantType && e.EpNo == epNo {
				return e.ID, nil
			}
		}
		// 合集里的绝对集数按 bgm 的排序号对上
		for _, e := range episodes {
			if e.Type == wantType && e.Sort == epNo {
				return e.ID, nil
			}
		}
	}
	// 章节表里没有：登记一条，UI 仍然按索引展示。
	title := fmt.Sprintf("第 %s 话", trimFloat(epNo))
	sort := epNo
	switch wantType {
	case store.EpSP:
		title = fmt.Sprintf("SP%02d", int(epNo))
		sort = 100 + epNo
	case store.EpOP:
		title = fmt.Sprintf("OP%02d", int(epNo))
		sort = 200 + epNo
	case store.EpED:
		title = fmt.Sprintf("ED%02d", int(epNo))
		sort = 300 + epNo
	case store.EpPV:
		title = fmt.Sprintf("PV%02d", int(epNo))
		sort = 400 + epNo
	case store.EpExtra:
		title = filepath.Base(c.RelPath)
		sort = 500 + epNo
	}
	if epNo == 0 {
		title = filepath.Base(c.RelPath)
	}
	id, err := s.st.UpsertEpisode(&store.Episode{
		WorkID: work.ID, Type: wantType, Sort: sort, EpNo: epNo, Title: title,
	})
	return id, err
}

func trimFloat(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%.1f", f)
}

// statAndHash 返回大小和校验值；太大的文件不算校验值。
func statAndHash(path string) (int64, string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, "", err
	}
	size := info.Size()
	if size == 0 || size > hashSizeCap {
		return size, "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return size, "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return size, "", err
	}
	return size, hex.EncodeToString(h.Sum(nil)), nil
}

// ---- 任务操作 ----

func (s *Service) Pause(ctx context.Context, id int64) error {
	t, unlock, err := s.lockTask(id)
	if err != nil {
		return err
	}
	defer unlock()
	if t.ExternalID != "" {
		adapter, err := s.reg.Get(t.Downloader)
		if err != nil {
			return err
		}
		if err := adapter.Pause(ctx, t.ExternalID); err != nil {
			return err
		}
	}
	t.Status = string(downloader.StatusPaused)
	t.SpeedBps = 0
	return s.st.UpdateTaskState(t)
}

func (s *Service) Resume(ctx context.Context, id int64) error {
	t, unlock, err := s.lockTask(id)
	if err != nil {
		return err
	}
	defer unlock()
	return s.resume(ctx, t)
}

func (s *Service) resume(ctx context.Context, t *store.Task) error {
	if t.ExternalID == "" {
		return s.requeue(t)
	}
	adapter, err := s.reg.Get(t.Downloader)
	if err != nil {
		return err
	}
	if err := adapter.Resume(ctx, t.ExternalID); err != nil {
		return err
	}
	t.Status = string(downloader.StatusDownloading)
	t.Error = ""
	return s.st.UpdateTaskState(t)
}

func (s *Service) requeue(t *store.Task) error {
	if err := s.st.RequeueTask(t); err != nil {
		return err
	}
	s.wakeSubmit()
	return nil
}

// Retry 失败任务重试（D2 失败：重试 / 更换源）。下载器里已经没有这个任务时重新提交。
func (s *Service) Retry(ctx context.Context, id int64) error {
	t, unlock, err := s.lockTask(id)
	if err != nil {
		return err
	}
	defer unlock()
	if t.ExternalID != "" {
		adapter, err := s.reg.Get(t.Downloader)
		if err != nil {
			return err
		}
		if _, err := adapter.Get(ctx, t.ExternalID); errors.Is(err, downloader.ErrNotFound) {
			return s.requeue(t)
		}
	}
	return s.resume(ctx, t)
}

// Dismiss 把任务移出列表，视频留着、照常播放。没有入库文件的任务没有可留的，直接删掉。
func (s *Service) Dismiss(ctx context.Context, id int64) error {
	t, unlock, err := s.lockTask(id)
	if err != nil {
		return err
	}
	defer unlock()
	counts, err := s.st.FileCountsByTask()
	if err != nil {
		return err
	}
	if counts[id] == 0 {
		return s.remove(ctx, t, false)
	}
	// 先移出列表再停，否则页面会弹「下载失败」
	if err := s.st.DismissTask(id); err != nil {
		return err
	}
	switch downloader.Status(t.Status) {
	case downloader.StatusWaiting, downloader.StatusDownloading, downloader.StatusPaused:
		if adapter, err := s.reg.Get(t.Downloader); err == nil && t.ExternalID != "" {
			_ = adapter.Remove(ctx, t.ExternalID, false)
		}
		t.Status, t.SpeedBps = string(downloader.StatusFailed), 0
		return s.st.UpdateTaskState(t)
	}
	return nil
}

// Remove 删除任务，也从下载器里去掉。默认不删源文件（C8），deleteFiles=true 时才删这次下载入库的那些文件。
func (s *Service) Remove(ctx context.Context, id int64, deleteFiles bool) error {
	t, unlock, err := s.lockTask(id)
	if err != nil {
		return err
	}
	defer unlock()
	return s.remove(ctx, t, deleteFiles)
}

func (s *Service) remove(ctx context.Context, t *store.Task, deleteFiles bool) error {
	var files []store.File
	if deleteFiles {
		all, err := s.st.ListFilesByWork(t.WorkID)
		if err != nil {
			return err
		}
		files = slices.DeleteFunc(all, func(f store.File) bool { return f.TaskID != t.ID })
		if len(files) > 0 { // 先确认目录在，再去动下载器
			if _, err := library.Check(s.st); err != nil {
				return err
			}
		}
	}
	if adapter, err := s.reg.Get(t.Downloader); err == nil && t.ExternalID != "" {
		_ = adapter.Remove(ctx, t.ExternalID, deleteFiles)
	}
	if err := s.deleteFiles(files); err != nil {
		return err
	}
	return s.st.DeleteTask(t.ID)
}

// deleteFiles 从磁盘和媒体库里删掉这些文件；磁盘上删不掉的，记录也留着。
func (s *Service) deleteFiles(files []store.File) error {
	if len(files) == 0 {
		return nil
	}
	root, err := library.Check(s.st)
	if err != nil {
		return err
	}
	for _, f := range files {
		full := archive.Abs(root, f.Path)
		if !archive.Within(root, full) {
			return fmt.Errorf("%s 不在归档根目录里，没有删除", full)
		}
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除文件失败：%w", err)
		}
		if err := s.st.DeleteFile(f.ID); err != nil {
			return err
		}
	}
	return nil
}

// DeleteFile 删掉一个文件：从媒体库里去掉，磁盘上的也删。
func (s *Service) DeleteFile(f *store.File) error { return s.deleteFiles([]store.File{*f}) }

// Clear 删掉全部任务和下载的文件，返回删了几个任务。
func (s *Service) Clear(ctx context.Context) (int, error) {
	n, err := s.st.CountFiles()
	if err != nil {
		return 0, err
	}
	if n > 0 { // 要么全清，要么一个都不动
		if _, err := library.Check(s.st); err != nil {
			return 0, err
		}
	}
	all, err := s.st.ListTasks("")
	if err != nil {
		return 0, err
	}
	for i, t := range all {
		if err := s.Remove(ctx, t.ID, true); err != nil {
			return i, err
		}
	}
	rest, err := s.st.ListFiles() // 任务早就没了的文件
	if err != nil {
		return len(all), err
	}
	return len(all), s.deleteFiles(rest)
}
