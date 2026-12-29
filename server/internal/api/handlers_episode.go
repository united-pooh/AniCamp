package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// fileDetail 是剧集详情页里一个已入库版本：文件本身、它对应的发布（字幕组 / 规格）、片头片尾区间。
type fileDetail struct {
	store.File
	Release *store.Release      `json:"release"`
	Skips   []store.SkipSegment `json:"skips"`
}

type episodeRef struct {
	ID    int64   `json:"id"`
	Type  int     `json:"type"`
	EpNo  float64 `json:"epNo"`
	Title string  `json:"title"`
}

type episodeDetail struct {
	Episode   episodeDTO   `json:"episode"`
	Work      workDTO      `json:"work"`
	Files     []fileDetail `json:"files"`
	Subtitles []store.File `json:"subtitles"` // 外挂字幕文件
	Tasks     []taskDTO    `json:"tasks"`
	Prev      *episodeRef  `json:"prev"`
	Next      *episodeRef  `json:"next"`
}

// handleEpisodeDetail 剧集详情页（/episodes/:id）一次要的所有数据。
// 媒体信息（ffprobe）不在这里算：版本多、探测慢，页面按文件单独取 /files/{id}/probe。
func (s *Server) handleEpisodeDetail(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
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
	work, err := s.st.GetWork(ep.WorkID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "作品不存在")
		return
	}

	ep.Summary = meta.PlainText(ep.Summary)
	dto := episodeDTO{Episode: *ep, Releases: []store.Release{}, Files: []store.File{}, Aired: episodeAired(*ep, work, time.Now())}
	if rels, _, err := s.st.ListReleasesForWork(work.ID); err == nil && rels[ep.ID] != nil {
		dto.Releases = rels[ep.ID]
	}
	allFiles, _ := s.st.ListFilesByEpisode(ep.ID)
	out := episodeDetail{Files: []fileDetail{}, Subtitles: []store.File{}, Tasks: []taskDTO{}}
	for _, f := range allFiles {
		if f.Role == store.RoleMain {
			dto.Files = append(dto.Files, f)
			fd := fileDetail{File: f, Skips: []store.SkipSegment{}}
			if f.ReleaseID > 0 {
				if rel, err := s.st.GetRelease(f.ReleaseID); err == nil {
					fd.Release = rel
				}
			}
			skips, _ := s.st.ListSkips(f.ID)
			for _, sg := range skips {
				if sg.Source != store.SkipNone {
					fd.Skips = append(fd.Skips, sg)
				}
			}
			out.Files = append(out.Files, fd)
		} else if f.Role == "sub" {
			out.Subtitles = append(out.Subtitles, f)
		}
	}
	if list, err := s.st.ProgressForWork(u.ID, work.ID); err == nil {
		for i := range list {
			if list[i].EpisodeID == ep.ID {
				p := list[i]
				dto.Progress = &p
				break
			}
		}
	}
	dto.CoverURL = episodeCover(*ep, dto.Files, dto.Progress)
	if tasks, err := s.st.ListTasksByEpisode(ep.ID); err == nil {
		for _, t := range tasks {
			out.Tasks = append(out.Tasks, s.taskDTO(t))
		}
	}

	// 上一集 / 下一集：同作品、同类型里按排序相邻的
	if all, err := s.st.ListEpisodes(work.ID); err == nil {
		var same []store.Episode
		for _, e := range all {
			if e.Type == ep.Type {
				same = append(same, e)
			}
		}
		sort.SliceStable(same, func(i, j int) bool { return same[i].Sort < same[j].Sort })
		for i, e := range same {
			if e.ID != ep.ID {
				continue
			}
			ref := func(x store.Episode) *episodeRef {
				return &episodeRef{ID: x.ID, Type: x.Type, EpNo: x.EpNo, Title: x.Title}
			}
			if i > 0 {
				out.Prev = ref(same[i-1])
			}
			if i+1 < len(same) {
				out.Next = ref(same[i+1])
			}
		}
	}

	out.Episode = dto
	out.Work = s.decorate(u.ID, []store.Work{*work})[0]
	writeJSON(w, http.StatusOK, out)
}
