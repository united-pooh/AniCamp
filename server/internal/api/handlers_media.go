package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/fonts"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// filePath 返回文件在磁盘上的完整路径，并校验它在归档根内。
func (s *Server) filePath(id int64) (*store.File, string, int, error) {
	f, full, err := s.st.LocateFile(id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", http.StatusNotFound, errors.New("文件不存在")
	}
	if err != nil {
		return nil, "", http.StatusInternalServerError, err
	}
	root, _ := s.st.ArchiveRoot()
	if !library.Allowed(s.st, root, full) {
		return nil, "", http.StatusForbidden, errors.New("文件不在归档目录里，也不在其他视频目录里")
	}
	if _, err := os.Stat(full); err != nil {
		if _, err := library.Check(s.st); err != nil && !f.ReadOnly {
			return nil, "", http.StatusServiceUnavailable, err
		}
		return nil, "", http.StatusNotFound, errors.New("文件已不在磁盘上")
	}
	return f, full, 0, nil
}

// ---- D22 剧集封面 ----

func (s *Server) handleEpisodeCover(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	ep, err := s.st.GetEpisode(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "剧集不存在")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	p, err := s.episodeImage(ctx, userFrom(r.Context()).ID, ep, r.URL.Query())
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, media.ErrNoCover) {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, p)
}

// resumeAt 是封面地址里 file / t 指定的那一帧（见 episodeCover）。
func resumeAt(q url.Values) (fileID int64, at float64, ok bool) {
	fileID, err := strconv.ParseInt(q.Get("file"), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	at, err = strconv.ParseFloat(q.Get("t"), 64)
	return fileID, at, err == nil && at >= 0 && at < 1e6 // 顺带挡掉 NaN
}

// episodeImage 按封面地址里的参数取单集封面，没有就下载或截帧。
func (s *Server) episodeImage(ctx context.Context, userID int64, ep *store.Episode, q url.Values) (string, error) {
	if fileID, at, ok := resumeAt(q); ok {
		if f, full, _, err := s.filePath(fileID); err == nil && f.EpisodeID == ep.ID {
			if p, err := s.media.ResumeFrame(ctx, userID, ep.ID, fileID, full, at); err == nil {
				return p, nil
			}
		}
	}
	return s.media.EpisodeCover(ctx, ep) // 没要退出时的画面，或者截不出来
}

// handleImage 中转 bgm / TMDB 的图片（走数据源代理并缓存），浏览器直连图床不通时海报也能显示。
func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("u")
	if !s.media.AllowsImage(raw) {
		writeErr(w, http.StatusBadRequest, "只中转 bgm / TMDB / 蜜柑的图片")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	load := s.media.Image
	if r.URL.Query().Get("size") == "card" {
		load = s.media.CardImage
	}
	p, err := load(ctx, raw)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=604800")
	http.ServeFile(w, r, p)
}

// ---- E1 探测 / 转码 ----

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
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
	info, err := s.media.Probe(r.Context(), full)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct {
		*media.ProbeInfo
		Playback media.PlaybackOptions `json:"playback"`
	}{info, s.media.PlaybackOptions(info)})
}

// handlePreview 返回进度条预览图：第 n 张对应片子里的哪一段，由探测结果里的 previewStep 决定。
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		writeErr(w, http.StatusBadRequest, "预览图序号无效")
		return
	}
	_, full, code, err := s.filePath(id)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	p, err := s.media.Preview(r.Context(), full, n)
	if err != nil {
		code := http.StatusUnprocessableEntity
		if errors.Is(err, media.ErrNoPreview) {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, p)
}

func hlsRequest(r *http.Request, id int64, full string) media.HLSRequest {
	q := r.URL.Query()
	audio, _ := strconv.Atoi(q.Get("audio"))
	return media.HLSRequest{FileID: id, Src: full, Audio: audio, Quality: q.Get("q"), Target: q.Get("target"), Copy: q.Get("copy") == "1", Key: q.Get("k")}
}

// handleHLSStatus 报告这一路转码的规格与进度（播放信息面板用），参数和 handleHLS 一样。只读，不会触发转码。
func (s *Server) handleHLSStatus(w http.ResponseWriter, r *http.Request) {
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
	st, err := s.media.HLSStatus(r.Context(), hlsRequest(r, id, full))
	if err != nil {
		writeErr(w, hlsStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleHLS 按需转码：index.m3u8 播放列表、init.mp4 初始化段、segNNNNN.m4s 分片。
// 查询参数：audio 音轨、q 画质、target 目标编码、copy=1 能只换封装就不重新编码、t 起播秒数（只用于播放列表）、k 缓存键。
func (s *Server) handleHLS(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	name, seg := r.PathValue("name"), media.ParseSegName(r.PathValue("name"))
	if name != "index.m3u8" && name != "init.mp4" && seg < 0 {
		writeErr(w, http.StatusBadRequest, "分片名无效")
		return
	}
	_, full, code, err := s.filePath(id)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	q, req := r.URL.Query(), hlsRequest(r, id, full)

	w.Header().Set("Cache-Control", "no-cache")
	var target string
	switch {
	case name == "index.m3u8":
		at, _ := strconv.ParseFloat(q.Get("t"), 64)
		list, err := s.media.HLSPlaylist(r.Context(), req, at)
		if err != nil {
			writeErr(w, hlsStatus(err), err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = io.WriteString(w, list)
		return
	case name == "init.mp4":
		at, _ := strconv.Atoi(q.Get("at"))
		target, err = s.media.HLSInit(r.Context(), req, at)
	default:
		target, err = s.media.HLSSegment(r.Context(), req, seg)
	}
	if err != nil {
		writeErr(w, hlsStatus(err), err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	http.ServeFile(w, r, target)
}

// hlsStatus：只有「再等等可能就好」的情况给 5xx，播放器会重试；其余给 4xx，直接报错。
func hlsStatus(err error) int {
	switch {
	case errors.Is(err, media.ErrNoSegment):
		return http.StatusNotFound
	case errors.Is(err, media.ErrStaleStream):
		return http.StatusGone
	case errors.Is(err, media.ErrTranscodeSlow), errors.Is(err, context.Canceled):
		return http.StatusServiceUnavailable
	}
	return http.StatusUnprocessableEntity
}

// ---- A4 转码设置（设置 → FFmpeg）----

func (s *Server) handleGetTranscode(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"config":   s.media.TranscodeConfig(),
		"defaults": media.DefaultTranscodeConfig(),
		"ffmpeg":   s.media.FFmpegStatus(r.Context()),
		"cache":    s.media.HLSCacheUsage(),
	})
}

func (s *Server) handlePutTranscode(w http.ResponseWriter, r *http.Request) {
	var c media.TranscodeConfig
	if err := readJSON(r, &c); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	c = c.WithDefaults()
	note(r, "changed", transcodeChanges(s.media.TranscodeConfig(), c))
	if err := c.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.st.SetJSON(media.TranscodeSettingKey, c); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.media.PruneHLS() // 上限可能调小了
	s.handleGetTranscode(w, r)
}

func (s *Server) handleClearTranscodeCache(w http.ResponseWriter, r *http.Request) {
	before := s.media.HLSCacheUsage()
	after := s.media.ClearHLS()
	note(r, "freedMB", (before.Bytes-after.Bytes)>>20)
	writeJSON(w, http.StatusOK, map[string]any{"cache": after, "freed": before.Bytes - after.Bytes})
}

// handlePlayed 由播放器在画面真正出来时调用：开始播放、换画质、换音轨各记一条操作日志。
func (s *Server) handlePlayed(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Event   string `json:"event"`
		Mode    string `json:"mode"`
		Quality string `json:"quality"`
		Audio   int    `json:"audio"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	mode := map[string]string{"direct": "直接播放", "remux": "换封装播放", "hls": "转码播放"}[req.Mode]
	name := map[string]string{"start": "开始播放", "quality": "切换画质", "audio": "切换音轨"}[req.Event]
	if mode == "" || name == "" {
		writeErr(w, http.StatusBadRequest, "播放事件无效")
		return
	}
	renameOp(r, name)
	note(r, "quality", req.Quality, "mode", mode)
	if req.Event == "audio" {
		note(r, "audio", req.Audio+1)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- E5 字幕 ----

// subtitleSource 找到字幕在哪个文件里：track = e<N> 内封第 N 条字幕；f<ID> 外挂字幕文件（index 为 -1）。
func (s *Server) subtitleSource(id int64, track string) (src string, index, code int, err error) {
	bad := func(msg string) (string, int, int, error) { return "", 0, http.StatusBadRequest, errors.New(msg) }
	if num, ok := strings.CutPrefix(track, "e"); ok {
		n, err := strconv.Atoi(num)
		if err != nil || n < 0 {
			return bad("字幕轨道无效")
		}
		_, full, code, err := s.filePath(id)
		return full, n, code, err
	}
	num, ok := strings.CutPrefix(track, "f")
	if !ok {
		return bad("字幕轨道无效")
	}
	subID, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return bad("字幕文件无效")
	}
	sf, full, code, err := s.filePath(subID)
	if err != nil {
		return "", 0, code, err
	}
	if sf.Role != "sub" {
		return bad("不是字幕文件")
	}
	return full, -1, 0, nil
}

// handleSubtitle 把文字字幕转成 WebVTT。
func (s *Server) handleSubtitle(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	track := strings.TrimSuffix(r.PathValue("track"), ".vtt")
	src, index, code, err := s.subtitleSource(id, track)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	key := track
	if index >= 0 {
		key = strconv.FormatInt(id, 10) + "-" + track
	}
	p, err := s.media.Subtitle(r.Context(), key, src, index)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	http.ServeFile(w, r, p)
}

type fontRef struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// handleASS 给出 ASS / SSA 字幕的原文和画它要用的字体，由网页里的 libass 画。
func (s *Server) handleASS(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	src, index, code, err := s.subtitleSource(id, r.PathValue("track"))
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	var text string
	if index >= 0 {
		text, err = s.media.EmbeddedASS(r.Context(), src, index)
	} else {
		text, err = media.ReadASS(src)
	}
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	used, own := fonts.InASS(text)
	if _, video, _, err := s.filePath(id); err == nil {
		own = append(own, s.media.AttachedFonts(video)...)
	}
	m := s.media.Fonts.Find(r.Context(), used, own)
	link := func(f fonts.Font) string {
		if f.Path == "" { // 夹在视频里的
			return fmt.Sprintf("/api/v1/files/%d/fonts/%s?v=%d", id, f.ID, f.ModTime)
		}
		return "/api/v1/fonts/" + f.ID
	}
	out := struct {
		Content  string   `json:"content"`
		Fonts    []string `json:"fonts"`
		Fallback *fontRef `json:"fallback"` // 缺字体、缺字时用的；null = 服务器上没有中文字体
		Missing  []string `json:"missing"`
	}{text, []string{}, nil, m.Missing}
	for _, f := range m.Fonts {
		out.Fonts = append(out.Fonts, link(f))
	}
	if m.Substitute != nil {
		out.Fallback = &fontRef{m.Name, link(*m.Substitute)}
	}
	writeJSON(w, http.StatusOK, out)
}

// 地址里带着文件的大小和修改时间，内容变了地址就变，可以一直缓存。
const fontCache = "private, max-age=31536000, immutable"

func (s *Server) handleFont(w http.ResponseWriter, r *http.Request) {
	p, ok := s.media.Fonts.Path(r.PathValue("fid"))
	if !ok {
		writeErr(w, http.StatusNotFound, media.ErrNoFont.Error())
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, media.ErrNoFont.Error())
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", fontCache)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// handleAttachedFont 发视频里附带的第 n 个字体。
func (s *Server) handleAttachedFont(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	n, nerr := strconv.Atoi(r.PathValue("n"))
	if err != nil || nerr != nil {
		writeErr(w, http.StatusBadRequest, "字体编号无效")
		return
	}
	_, full, code, err := s.filePath(id)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	f, err := s.media.OpenAttachedFont(full, n)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", fontCache)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", f.ModTime, f)
}

// handleFontState 报告「字体路径」和「备用字体路径」各找到多少字体（设置 → 播放）。
func (s *Server) handleFontState(w http.ResponseWriter, r *http.Request) {
	main, backup, scanning := s.media.Fonts.State()
	writeJSON(w, http.StatusOK, map[string]any{"main": main, "backup": backup, "scanning": scanning})
}

// handlePGS 取内封 PGS 图形字幕在 at 秒附近的一段（.sup 原始数据），由网页解码。
// 这一段能用在哪几秒写在响应头里，网页据此决定什么时候取下一段。
func (s *Server) handlePGS(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	num, embedded := strings.CutPrefix(r.PathValue("track"), "e")
	index, err := strconv.Atoi(num)
	if !embedded || err != nil || index < 0 {
		writeErr(w, http.StatusBadRequest, "字幕轨道无效")
		return
	}
	at, err := strconv.ParseFloat(r.URL.Query().Get("at"), 64)
	if err != nil || !(at >= 0 && at < 1e6) {
		writeErr(w, http.StatusBadRequest, "播放位置无效")
		return
	}
	_, full, code, err := s.filePath(id)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	part, err := s.media.PGS(r.Context(), full, index, at)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Part-Start", strconv.FormatFloat(part.Start, 'f', -1, 64))
	w.Header().Set("X-Part-End", strconv.FormatFloat(part.End, 'f', -1, 64))
	http.ServeFile(w, r, part.File)
}

// ---- D23 / E4 跳过片头片尾 ----

func (s *Server) handleGetSkips(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	f, full, code, err := s.filePath(id)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	work, err := s.st.GetWork(f.WorkID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	var ep *store.Episode
	if f.EpisodeID > 0 {
		ep, _ = s.st.GetEpisode(f.EpisodeID)
	}
	duration, _ := strconv.ParseFloat(r.URL.Query().Get("duration"), 64)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	segs, err := s.media.SkipsFor(ctx, f, full, work, ep, duration)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"segments": segs, "autoSkip": s.loadSettings().AutoSkip})
}

func (s *Server) handleSetSkip(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		Kind            string  `json:"kind"`
		StartSec        float64 `json:"startSec"`
		EndSec          float64 `json:"endSec"`
		ApplyToSubgroup bool    `json:"applyToSubgroup"`
	}
	if err := readJSON(r, &req); err != nil || (req.Kind != "op" && req.Kind != "ed") || req.EndSec <= req.StartSec || req.StartSec < 0 {
		writeErr(w, http.StatusBadRequest, "区间无效：需要 op / ed，且结束晚于开始")
		return
	}
	if _, err := s.st.GetFile(id); err != nil {
		writeErr(w, http.StatusNotFound, "文件不存在")
		return
	}
	note(r, "kind", skipName(req.Kind), "range", fmt.Sprintf("%.0f–%.0f 秒", req.StartSec, req.EndSec))
	targets := []int64{id}
	if req.ApplyToSubgroup {
		sibs, _ := s.st.SiblingFiles(id)
		for _, sf := range sibs {
			targets = append(targets, sf.ID)
		}
	}
	for _, fid := range targets {
		if err := s.st.For(r.Context()).UpsertSkip(store.SkipSegment{FileID: fid, Kind: req.Kind, StartSec: req.StartSec, EndSec: req.EndSec, Source: store.SkipManual}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	note(r, "applied", len(targets))
	writeJSON(w, http.StatusOK, map[string]any{"applied": len(targets)})
}

func (s *Server) handleDeleteSkip(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	kind := r.PathValue("kind")
	if kind != "op" && kind != "ed" {
		writeErr(w, http.StatusBadRequest, "只能删 op / ed")
		return
	}
	note(r, "kind", skipName(kind))
	if err := s.st.For(r.Context()).DeleteSkip(id, kind, store.SkipManual); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- B2 手动映射剧集 / C8 删除版本 ----

func (s *Server) handleRemapFile(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	var req struct {
		EpisodeID int64 `json:"episodeId"`
	}
	if err := readJSON(r, &req); err != nil || req.EpisodeID <= 0 {
		writeErr(w, http.StatusBadRequest, "要绑定的剧集无效")
		return
	}
	f, err := s.st.GetFile(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "文件不存在")
		return
	}
	ep, err := s.st.GetEpisode(req.EpisodeID)
	if err != nil || ep.WorkID != f.WorkID {
		writeErr(w, http.StatusBadRequest, "剧集不属于这部作品")
		return
	}
	work, err := s.st.GetWork(f.WorkID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	role := library.Role(ep, f.Role)
	logical := library.LogicalName(work, ep, role)
	note(r, "into", store.EpisodeName(ep.Type, ep.EpNo))
	if err := s.st.For(r.Context()).UpdateFileBinding(id, ep.ID, role, logical); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logicalName": logical})
}

// handleDeleteFile 删除一个版本：默认只从媒体库里去掉，deleteFile=true 才删磁盘文件（C8 二次确认在前端）。
func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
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
	deleteFile := r.URL.Query().Get("deleteFile") == "true"
	note(r, "deleteFile", deleteFile)
	if deleteFile {
		err = s.tasks.DeleteFile(r.Context(), f)
	} else {
		err = s.st.For(r.Context()).DeleteFile(id)
	}
	if err != nil {
		s.writeLibraryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
