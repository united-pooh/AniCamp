package library

import (
	"fmt"
	"path"
	"strconv"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// episodeType 是这类文件对应的章节类型。
func episodeType(c archive.Classified) int {
	switch {
	case c.Role == store.RoleSP:
		return store.EpSP
	case c.Role != store.RoleExtra:
		return store.EpMain
	case c.Kind == archive.KindOP:
		return store.EpOP
	case c.Kind == archive.KindED:
		return store.EpED
	case c.Kind == archive.KindPV:
		return store.EpPV
	}
	return store.EpExtra
}

// episodeNo：NCOP / NCED 这类没写编号的附加内容按 1 号算，避免出现 OP00。
func episodeNo(c archive.Classified) float64 {
	if c.EpisodeNo == 0 && (c.Role == store.RoleSP || c.Role == store.RoleExtra) {
		return 1
	}
	return c.EpisodeNo
}

// EpisodeFor 找到文件属于哪一集；章节表里没有就登记一条（B4）。
func EpisodeFor(st *store.Store, workID int64, episodes []store.Episode, c archive.Classified) (*store.Episode, error) {
	typ, no := episodeType(c), episodeNo(c)
	if e := store.MatchEpisode(episodes, typ, no); e != nil {
		return e, nil
	}
	e := &store.Episode{WorkID: workID, Type: typ, EpNo: no, Sort: no + float64(typ)*100}
	number := strconv.FormatFloat(no, 'f', -1, 64)
	switch {
	case no == 0 || typ == store.EpExtra:
		e.Title = path.Base(c.RelPath)
	case typ == store.EpMain:
		e.Title = "第 " + number + " 话"
	default:
		e.Title = fmt.Sprintf("%s%02d", map[int]string{store.EpSP: "SP", store.EpOP: "OP", store.EpED: "ED", store.EpPV: "PV"}[typ], int(no))
	}
	var err error
	e.ID, err = st.UpsertEpisode(e)
	return e, err
}

// Role 是绑到这一集的文件该有的角色；字幕还是字幕。
func Role(ep *store.Episode, was string) string {
	switch {
	case was == store.RoleSub:
		return store.RoleSub
	case ep.Type == store.EpMain:
		return store.RoleMain
	case ep.Type == store.EpSP:
		return store.RoleSP
	}
	return store.RoleExtra
}

// LogicalName 是界面上显示的标准名（SxxExx），用绑定到的那一集的集号，不是文件名里可能是绝对集数的那个。
func LogicalName(w *store.Work, ep *store.Episode, role string) string {
	kind := archive.KindMain
	switch ep.Type {
	case store.EpSP:
		kind = archive.KindSP
	case store.EpOP:
		kind = archive.KindOP
	case store.EpED:
		kind = archive.KindED
	case store.EpPV:
		kind = archive.KindPV
	case store.EpExtra:
		kind = archive.KindCM
	}
	name := archive.LogicalName(w.TitleCN, archive.SeasonFromTitle(w.TitleRomaji, w.TitleCN, w.TitleOrig), kind, ep.EpNo)
	if role == store.RoleSub {
		name += " · 字幕"
	}
	return name
}
