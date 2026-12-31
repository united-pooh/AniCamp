package ops

import (
	"context"
	"errors"
	"fmt"

	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/store"
)

type MetadataResult struct {
	Work        bool   `json:"work"`
	Episodes    int    `json:"episodes"`
	Stills      int    `json:"stills"`
	Banner      bool   `json:"banner"`
	StillsError string `json:"stillsError,omitempty"` // 剧照这一步没成（没填 TMDB key / 没有 TMDB 对应 / 网络），其余部分照常
}

// RefreshMetadata 作品级（episodeID = 0）或单集级的「获取元数据」：bgm 的信息 + TMDB 的剧照 / 背景图。
func (s *Service) RefreshMetadata(ctx context.Context, w *store.Work, replace bool, episodeID int64) (MetadataResult, error) {
	var out MetadataResult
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

// ---- 带记录的版本，给 MCP 用 ----

func (s *Service) FillMetadata(ctx context.Context, op Op, workID int64) (res MetadataResult, callID int64, err error) {
	w, err := s.st.GetWork(workID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			err = fmt.Errorf("没有编号 %d 的作品", workID)
		}
		s.recordFailure(op, err)
		return res, 0, err
	}
	callID, err = s.tracked(op, func() (string, error) {
		var err error
		res, err = s.RefreshMetadata(store.WithSource(ctx, op.source()), w, false, 0)
		text := fmt.Sprintf("%s：核对 %d 集，补了 %d 张剧照", w.Name(), res.Episodes, res.Stills)
		if res.StillsError != "" {
			text += "；剧照没补成"
		}
		return text, err
	})
	return res, callID, err
}

// ScanText 用一句话说检查的结果。
func ScanText(r *library.Report) string {
	text := fmt.Sprintf("检查了 %d 个文件，丢失 %d 个", r.Checked, len(r.Missing))
	for _, x := range []struct {
		n    int
		what string
	}{{r.Moved, "换了位置、已认回"}, {len(r.Extra), "在盘上但不在媒体库"}, {len(r.Doubt), "集数可疑"}} {
		if x.n > 0 {
			text += fmt.Sprintf("，%s %d 个", x.what, x.n)
		}
	}
	return text
}

func (s *Service) Verify(op Op) (res *library.Report, callID int64, err error) {
	callID, err = s.tracked(op, func() (string, error) {
		var err error
		if res, err = library.Scan(s.st.As(op.source())); err != nil {
			return "", err
		}
		return ScanText(res), nil
	})
	return res, callID, err
}

func (s *Service) Backup(op Op) (b *backup.Backup, callID int64, err error) {
	callID, err = s.tracked(op, func() (string, error) {
		var err error
		if b, err = s.backups.Create(backup.Manual); err != nil {
			return "", err
		}
		return "备份到 " + b.Name, nil
	})
	return b, callID, err
}
