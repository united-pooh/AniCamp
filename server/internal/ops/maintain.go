package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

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

type MissingFile struct {
	FileID      int64  `json:"fileId"`
	WorkID      int64  `json:"workId"`
	WorkTitle   string `json:"workTitle"`
	LogicalName string `json:"logicalName"`
	Path        string `json:"path"`
}

type VerifyResult struct {
	Checked   int           `json:"checked"`
	Missing   []MissingFile `json:"missing"`
	Manifests int           `json:"manifests"`
}

// VerifyFiles 逐个核对登记的文件还在不在，并重写各作品目录里的 manifest。
func (s *Service) VerifyFiles() (*VerifyResult, error) {
	works, err := s.st.ListWorks(store.WorkFilter{})
	if err != nil {
		return nil, err
	}
	out := &VerifyResult{Missing: []MissingFile{}}
	for _, wk := range works {
		files, _ := s.st.ListFilesByWork(wk.ID)
		if len(files) == 0 {
			continue
		}
		dirs := map[string]bool{}
		for _, f := range files {
			_, dir, err := s.st.FilePath(f.ID)
			if err != nil {
				continue
			}
			out.Checked++
			full := filepath.Join(dir, filepath.FromSlash(f.RelPath))
			if _, err := os.Stat(full); err != nil {
				out.Missing = append(out.Missing, MissingFile{f.ID, wk.ID, wk.TitleCN, f.LogicalName, full})
			}
			if dir != "" {
				dirs[dir] = true
			}
		}
		for dir := range dirs {
			wcopy := wk
			if err := s.tasks.WriteManifest(&wcopy, dir); err == nil {
				out.Manifests++
			}
		}
	}
	return out, nil
}

// SnapshotDB 把数据库存一份到备份目录。
func (s *Service) SnapshotDB() (name string, size int64, err error) {
	if err := os.MkdirAll(s.backupDir, 0o755); err != nil {
		return "", 0, err
	}
	name = "anicamp-" + time.Now().Format("20060102-150405") + ".db"
	full := filepath.Join(s.backupDir, name)
	if _, err := s.st.DB().Exec(`VACUUM INTO ?`, full); err != nil {
		return "", 0, fmt.Errorf("备份失败：%w", err)
	}
	if info, err := os.Stat(full); err == nil {
		size = info.Size()
	}
	return name, size, nil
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
		res, err = s.RefreshMetadata(ctx, w, false, 0)
		text := fmt.Sprintf("%s：核对 %d 集，补了 %d 张剧照", w.Name(), res.Episodes, res.Stills)
		if res.StillsError != "" {
			text += "；剧照没补成"
		}
		return text, err
	})
	return res, callID, err
}

func (s *Service) Verify(op Op) (res *VerifyResult, callID int64, err error) {
	callID, err = s.tracked(op, func() (string, error) {
		var err error
		if res, err = s.VerifyFiles(); err != nil {
			return "", err
		}
		return fmt.Sprintf("检查了 %d 个文件，丢失 %d 个", res.Checked, len(res.Missing)), nil
	})
	return res, callID, err
}

func (s *Service) Backup(op Op) (name string, size, callID int64, err error) {
	callID, err = s.tracked(op, func() (string, error) {
		var err error
		if name, size, err = s.SnapshotDB(); err != nil {
			return "", err
		}
		return "备份到 " + name, nil
	})
	return name, size, callID, err
}
