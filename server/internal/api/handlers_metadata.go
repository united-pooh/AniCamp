package api

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// episodeCoverURL 是单集封面的地址。后面带版本号：剧照换了（纠错、重新获取、自己传图）地址就变，
// 浏览器不会再用缓存里的旧图——封面接口本身允许缓存 24 小时。
func episodeCoverURL(e store.Episode) string {
	sum := sha1.Sum([]byte(e.StillURL + "|" + strconv.FormatInt(e.StillCustom, 10)))
	return fmt.Sprintf("/api/v1/episodes/%d/cover?v=%s", e.ID, hex.EncodeToString(sum[:4]))
}

// episodeCover 是这一集对外的封面地址，没有图时为空。看到一半的集用退出时的那一帧，看完或重置后回到剧照；
// 用户自己传了剧照的始终用他传的。
func episodeCover(e store.Episode, files []store.File, p *store.Progress) string {
	if p.Partway() && e.StillCustom == 0 && slices.ContainsFunc(files, func(f store.File) bool { return f.ID == p.FileID }) {
		return fmt.Sprintf("/api/v1/episodes/%d/cover?file=%d&t=%.3f", e.ID, p.FileID, p.PositionSec)
	}
	if e.StillURL != "" || e.StillCustom > 0 || len(files) > 0 {
		return episodeCoverURL(e)
	}
	return ""
}

// withCustomImages 用户自己传过海报 / 背景图的作品，对外的地址换成自定义图（不改库里 bgm / TMDB 的原地址，恢复默认就回去了）。
func withCustomImages(w store.Work) store.Work {
	if w.CoverCustom > 0 {
		w.CoverURL = fmt.Sprintf("/api/v1/works/%d/image?kind=poster&v=%d", w.ID, w.CoverCustom)
	}
	if w.BannerCustom > 0 {
		w.BannerURL = fmt.Sprintf("/api/v1/works/%d/image?kind=banner&v=%d", w.ID, w.BannerCustom)
	}
	return w
}

type metadataReq struct {
	Mode string `json:"mode"` // missing = 补齐缺少的；replace = 覆盖所有
}

type metadataResp struct {
	Work        bool   `json:"work"`
	Episodes    int    `json:"episodes"`
	Stills      int    `json:"stills"`
	Banner      bool   `json:"banner"`
	StillsError string `json:"stillsError,omitempty"` // 剧照这一步没成（没填 TMDB key / 没有 TMDB 对应 / 网络），其余部分照常
}

func parseMode(r *http.Request) (replace bool, err error) {
	var req metadataReq
	if err := readJSON(r, &req); err != nil {
		return false, errors.New("请求格式错误")
	}
	switch req.Mode {
	case "missing":
		return false, nil
	case "replace":
		return true, nil
	}
	return false, errors.New("mode 只能是 missing（补齐缺少的）或 replace（覆盖所有）")
}

// refreshMetadata 作品级（episodeID = 0）或单集级的「获取元数据」：bgm 的信息 + TMDB 的剧照 / 背景图。
func (s *Server) refreshMetadata(ctx context.Context, w *store.Work, replace bool, episodeID int64) (metadataResp, error) {
	var out metadataResp
	_ = s.syncer.BangumiData().Ensure(ctx) // 取 TMDB / 蜜柑等外部 ID；失败不拦，用缓存的
	mode := media.StillsMissing
	if replace {
		mode = media.StillsReplace
	}
	early := *w
	if bd, ok := s.syncer.BangumiData().Get(w.BgmSubjectID); ok && early.TmdbID == "" {
		early.TmdbID = bd.TmdbID
	}
	applyStills := s.media.PrepareStills(ctx, &early, mode, episodeID) // 和下面的 bgm 请求同时取

	oldCover, oldBanner := w.CoverURL, w.BannerURL
	mr, err := s.syncer.RefreshMetadata(ctx, w, replace, episodeID)
	out.Work, out.Episodes = mr.Work, mr.Episodes
	if err != nil {
		return out, err
	}
	fresh, err := s.st.GetWork(w.ID)
	if err != nil {
		return out, err
	}
	if replace && episodeID == 0 { // 海报 / 背景图的缓存清掉，下次显示时重新取
		if fresh.CoverURL != oldCover {
			s.media.PurgeImage(oldCover)
		}
		s.media.PurgeImage(fresh.CoverURL)
		s.media.PurgeImage(oldBanner)
	}
	sr, err := applyStills(fresh)
	out.Stills, out.Banner = sr.Stills, sr.Banner
	if err != nil {
		out.StillsError = err.Error()
	}
	return out, nil
}

func (s *Server) metadataHandler(episodeScope bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "id 无效")
			return
		}
		replace, err := parseMode(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		workID, episodeID := id, int64(0)
		if episodeScope {
			ep, err := s.st.GetEpisode(id)
			if err != nil {
				writeErr(w, http.StatusNotFound, "剧集不存在")
				return
			}
			workID, episodeID = ep.WorkID, ep.ID
		}
		work, err := s.st.GetWork(workID)
		if err != nil {
			writeErr(w, http.StatusNotFound, "作品不存在")
			return
		}
		note(r, "replace", replace)
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		res, err := s.refreshMetadata(ctx, work, replace, episodeID)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		note(r, "episodes", res.Episodes, "stills", res.Stills, "banner", res.Banner, "stillsError", res.StillsError)
		writeJSON(w, http.StatusOK, res)
	}
}

// ---- 自定义图片 ----

func (s *Server) readUpload(w http.ResponseWriter, r *http.Request, kind string, id int64) (int64, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, media.MaxCustomImage+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "没收到图片，或者图片超过 12MB")
		return 0, false
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "请用表单字段 file 上传图片")
		return 0, false
	}
	defer f.Close()
	v, err := s.media.SaveCustomImage(kind, id, f)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, media.ErrNotImage) || errors.Is(err, media.ErrImageTooLarge) {
			code = http.StatusBadRequest
		}
		writeErr(w, code, err.Error())
		return 0, false
	}
	return v, true
}

func (s *Server) handlePutEpisodeImage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	if _, err := s.st.GetEpisode(id); err != nil {
		writeErr(w, http.StatusNotFound, "剧集不存在")
		return
	}
	v, ok := s.readUpload(w, r, "still", id)
	if !ok {
		return
	}
	if err := s.st.SetEpisodeStillCustom(id, v); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ep, _ := s.st.GetEpisode(id)
	writeJSON(w, http.StatusOK, map[string]any{"coverUrl": episodeCoverURL(*ep)})
}

func (s *Server) handleDeleteEpisodeImage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 无效")
		return
	}
	if err := s.media.RemoveCustomImage("still", id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.st.SetEpisodeStillCustom(id, 0); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func imageKind(r *http.Request) (string, bool) {
	k := r.URL.Query().Get("kind")
	return k, k == "poster" || k == "banner"
}

func (s *Server) handlePutWorkImage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	kind, okKind := imageKind(r)
	if err != nil || !okKind {
		writeErr(w, http.StatusBadRequest, "需要 kind=poster 或 kind=banner")
		return
	}
	if _, err := s.st.GetWork(id); err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}
	v, ok := s.readUpload(w, r, kind, id)
	if !ok {
		return
	}
	if err := s.st.SetWorkImageCustom(id, kind, v); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note(r, "kind", kind)
	writeJSON(w, http.StatusOK, map[string]any{"version": v})
}

func (s *Server) handleDeleteWorkImage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	kind, okKind := imageKind(r)
	if err != nil || !okKind {
		writeErr(w, http.StatusBadRequest, "需要 kind=poster 或 kind=banner")
		return
	}
	if err := s.media.RemoveCustomImage(kind, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.st.SetWorkImageCustom(id, kind, 0); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note(r, "kind", kind)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetWorkImage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	kind, okKind := imageKind(r)
	if err != nil || !okKind {
		writeErr(w, http.StatusBadRequest, "需要 kind=poster 或 kind=banner")
		return
	}
	p, ok := s.media.CustomImagePath(kind, id)
	if !ok {
		writeErr(w, http.StatusNotFound, "没有自定义图片")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=604800") // 地址里带版本号，换图地址就变
	http.ServeFile(w, r, p)
}
