package api

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/media"
)

// homeArt 是首页要用的图：打开时舞台上的那张大图，和各处的封面，按页面从上到下的顺序。
type homeArt struct {
	still  string // 舞台上那一集的封面地址，没有就用下面两个
	banner string
	cover  media.Cover
	work   int64
	custom bool // 横幅是用户自己传的
	covers []media.Cover
}

// fullArt 在包里标明这是作品图的原图；同一个地址不加它的是缩小的封面。前端的 lib/coverPack.ts 用同样的写法。
const fullArt = "full:"

// followRows 是首页「在追」先列几部，其余折起来；和前端 HomePage.tsx 的 FOLLOW_ROWS 一致。
const followRows = 12

func artOf(board homeBoard, doing []workDTO, week []homeDay, todayWeekday int) homeArt {
	var a homeArt
	cover := func(w workDTO) media.Cover {
		c := media.Cover{URL: w.CoverURL}
		if w.CoverCustom > 0 {
			c.Custom = w.ID
		}
		return c
	}
	var follow []workDTO
	seen := map[int64]bool{}
	add := func(w workDTO) {
		if !seen[w.ID] {
			seen[w.ID] = true
			follow = append(follow, w)
		}
	}
	for _, c := range slices.Concat(board.Continue, board.Ready, board.Updates, board.Waiting) {
		if a.work == 0 {
			a.work, a.cover, a.banner, a.custom = c.Work.ID, cover(c.Work), c.Work.BannerURL, c.Work.BannerCustom > 0
			if c.Episode != nil {
				a.still = c.Episode.CoverURL
			}
		}
		add(c.Work)
	}
	for _, w := range doing {
		add(w)
	}
	covers := func(works []workDTO) {
		for _, w := range works {
			a.covers = append(a.covers, cover(w))
		}
	}
	days := func(today bool) {
		for _, d := range week {
			if (d.Weekday == todayWeekday) == today {
				covers(d.Works)
			}
		}
	}
	// 折起来的和其他几天的放在后面：点开时早就到了，又不拖慢第一屏
	shown := min(followRows, len(follow))
	covers(follow[:shown])
	days(true)
	covers(follow[shown:])
	days(false)
	return a
}

// stage 是舞台大图。fetch 为 false 时只用已经备好的；为 true 时没有就去下载或截帧。
func (s *Server) stage(ctx context.Context, userID int64, a homeArt, fetch bool) media.PackFile {
	if a.still != "" {
		u, err := url.Parse(a.still)
		if err != nil {
			return media.PackFile{}
		}
		id, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/api/v1/episodes/"), "/cover"), 10, 64)
		ep, err := s.st.GetEpisode(id)
		if err != nil {
			return media.PackFile{}
		}
		if fetch {
			p, _ := s.episodeImage(ctx, userID, ep, u.Query())
			return media.PackFile{Key: a.still, Path: p}
		}
		if fileID, at, ok := resumeAt(u.Query()); ok {
			return media.PackFile{Key: a.still, Path: s.media.ReadyResumeFrame(userID, ep.ID, fileID, at)}
		}
		return media.PackFile{Key: a.still, Path: s.media.ReadyEpisodeCover(ep)}
	}
	raw, kind, custom := a.banner, "banner", a.custom
	if raw == "" {
		raw, kind, custom = a.cover.URL, "poster", a.cover.Custom > 0
	}
	if raw == "" {
		return media.PackFile{}
	}
	f := media.PackFile{Key: fullArt + raw}
	switch {
	case custom:
		f.Path, _ = s.media.CustomImagePath(kind, a.work)
	case fetch:
		f.Path, _ = s.media.Image(ctx, raw)
	default:
		f.Path = s.media.ReadyImage(raw)
	}
	return f
}

// handleHomeArt 把首页的图打成一个包给齐。一张一个请求时，浏览器同时只开 6 条连接，一百多张要排很久的队。
func (s *Server) handleHomeArt(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	h, err := s.home(u.ID) // 和首页的数据同时来取，用的是同一份，不会算两遍
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	pack := s.media.NewPack(s.stage(r.Context(), u.ID, h.art, false), h.art.covers)
	w.Header().Set("Cache-Control", "private, no-cache") // 每次问一声，没变就用浏览器里存的
	w.Header().Set("ETag", pack.Tag)
	if r.Header.Get("If-None-Match") == pack.Tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	raw, err := pack.Bytes()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	_, _ = w.Write(raw)
}

const homeEvery = 15 * time.Second

// KeepHomeReady 让首页随时能马上打开：库里有改动、换了一天，就在后台重新算好，图也先备好。
// 舞台用的是上次退出时的那一帧，等打开首页再从机械盘上截，要等一两秒。
func (s *Server) KeepHomeReady(ctx context.Context) {
	tick := time.NewTicker(homeEvery)
	defer tick.Stop()
	last := int64(-1)
	ready := map[int64]*homeData{}
	for {
		version, err := s.st.Version()
		if quiet := version == last; err == nil && (quiet || last < 0) { // 正在播放、同步时一直有写入，等停下来再算
			for _, id := range s.homeUsers() {
				h, err := s.home(id)
				if err != nil {
					logx.L("api").Warn("提前算首页失败", "err", err)
					continue
				}
				if ready[id] != h {
					ready[id] = h
					s.prepareArt(ctx, id, h.art)
				}
			}
		}
		last = version
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// homeUsers 是开过首页的人；刚启动时还不知道是谁，先按第一个用户备着。
func (s *Server) homeUsers() []int64 {
	s.homeMu.Lock()
	ids := slices.Collect(maps.Keys(s.homes))
	s.homeMu.Unlock()
	if len(ids) == 0 {
		if id, err := s.st.FirstUserID(); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

func (s *Server) prepareArt(ctx context.Context, userID int64, a homeArt) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	s.stage(ctx, userID, a, true)
	s.media.MakeThumbs(ctx, a.covers)
}
