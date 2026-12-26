package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// 操作日志：用户在页面上做的每个改动记一条，成功记 INFO，失败记 WARN 并带原因。
// 日志页的「只看操作」按这个模块名筛选。
const opMod = "action"

const opKey ctxKey = "op"

type opLog struct {
	name  string
	attrs []any
}

// op 注册一个要登录、会改数据的接口，并记操作日志。处理函数里用 note 补上改的是什么。
func (s *Server) op(pattern, name string, h http.HandlerFunc) {
	s.mux.Handle(pattern, s.auth(logged(name, func(w http.ResponseWriter, r *http.Request) {
		note(r, s.subject(r)...) // 先查好名字，删除之后就查不到了
		h(w, r)
	})))
}

// opPublic 同 op，但不要求登录（登录、退出、首次设置）。
func (s *Server) opPublic(pattern, name string, h http.HandlerFunc) {
	s.mux.Handle(pattern, logged(name, h))
}

func logged(name string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := &opLog{name: name}
		ow := &opWriter{ResponseWriter: w, code: http.StatusOK}
		h(ow, r.WithContext(context.WithValue(r.Context(), opKey, o)))
		if ow.code >= http.StatusBadRequest {
			logx.L(opMod).Warn(o.name+"失败", append(withUser(r.Context(), o.attrs), "err", ow.err)...)
			return
		}
		logx.L(opMod).Info(o.name, withUser(r.Context(), o.attrs)...)
	})
}

func withUser(ctx context.Context, attrs []any) []any {
	if u := userFrom(ctx); u != nil {
		return append(attrs, "user", u.Username)
	}
	return attrs
}

// logEvent 记一条不对应单独接口的操作，比如放着放着看完了一集。
func logEvent(r *http.Request, name string, attrs ...any) {
	logx.L(opMod).Info(name, withUser(r.Context(), attrs)...)
}

// opWriter 记下状态码；writeErr 会把给用户看的失败原因放进来。
type opWriter struct {
	http.ResponseWriter
	code int
	err  string
}

func (w *opWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

// note 给当前这条操作日志补字段。
func note(r *http.Request, attrs ...any) {
	if o, ok := r.Context().Value(opKey).(*opLog); ok {
		o.attrs = append(o.attrs, attrs...)
	}
}

// renameOp 用于同一个接口做相反的两件事，比如设为 / 取消最爱。
func renameOp(r *http.Request, name string) {
	if o, ok := r.Context().Value(opKey).(*opLog); ok {
		o.name = name
	}
}

// ---- 把 id 换成人能看懂的名字 ----

// subject 按地址认出操作的是哪部番、哪一集、哪个任务。
func (s *Server) subject(r *http.Request) []any {
	id, err := pathID(r)
	if err != nil {
		return nil
	}
	switch kind, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/"); kind {
	case "works":
		return []any{"work", s.workName(id)}
	case "series":
		return []any{"series", s.seriesName(id)}
	case "episodes":
		return s.episodeAttrs(id)
	case "files":
		return s.fileAttrs(id)
	case "tasks":
		if t, err := s.st.GetTask(id); err == nil {
			return taskAttrs(t)
		}
		return []any{"taskId", id}
	}
	return nil
}

func (s *Server) workName(id int64) string {
	w, err := s.st.GetWork(id)
	if err != nil {
		return fmt.Sprintf("#%d", id)
	}
	return firstNonEmpty(w.TitleCN, w.TitleOrig, fmt.Sprintf("#%d", id))
}

func (s *Server) workNames(ids []int64) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = s.workName(id)
	}
	return strings.Join(names, "、")
}

func (s *Server) seriesName(id int64) string {
	sr, err := s.st.GetSeries(id)
	if err != nil {
		return fmt.Sprintf("#%d", id)
	}
	return sr.Name
}

func epName(typ int, no float64) string {
	n := strconv.FormatFloat(no, 'f', -1, 64)
	switch typ {
	case store.EpMain:
		return "第 " + n + " 集"
	case store.EpSP:
		return "SP " + n
	case store.EpOP:
		return "OP " + n
	case store.EpED:
		return "ED " + n
	case store.EpPV:
		return "PV " + n
	}
	return "其他 " + n
}

// episodeAttrs 是「哪部番的哪一集」。
func (s *Server) episodeAttrs(id int64) []any {
	ep, err := s.st.GetEpisode(id)
	if err != nil {
		return []any{"ep", fmt.Sprintf("#%d", id)}
	}
	return []any{"work", s.workName(ep.WorkID), "ep", epName(ep.Type, ep.EpNo)}
}

func (s *Server) fileAttrs(id int64) []any {
	f, _, err := s.st.FilePath(id)
	if err != nil {
		return []any{"file", fmt.Sprintf("#%d", id)}
	}
	if f.EpisodeID == 0 {
		return []any{"work", s.workName(f.WorkID), "file", f.RelPath}
	}
	return append(s.episodeAttrs(f.EpisodeID), "file", f.RelPath)
}

func taskAttrs(t *store.Task) []any {
	return []any{"work", t.WorkTitle, "ep", epName(t.EpisodeType, t.EpisodeNo), "taskId", t.ID}
}

func onOff(v bool) string {
	if v {
		return "开"
	}
	return "关"
}

// changes 收集「哪一项从什么改成了什么」。
type changes []string

func (c *changes) add(label string, before, after any) {
	b, a := fmt.Sprint(before), fmt.Sprint(after)
	if b != a {
		*c = append(*c, fmt.Sprintf("%s %s → %s", label, firstNonEmpty(b, "空"), firstNonEmpty(a, "空")))
	}
}

// secret 只写改过，不写值。
func (c *changes) secret(label string, before, after any) {
	if before != after {
		*c = append(*c, label+" 已修改")
	}
}

func (c changes) String() string {
	if len(c) == 0 {
		return "没有变化"
	}
	return strings.Join(c, "；")
}

func settingsChanges(a, b settingsPayload) changes {
	var c changes
	c.add("归档根目录", a.ArchiveRoot, b.ArchiveRoot)
	c.add("下发到", a.Downloaders.Active, b.Downloaders.Active)
	c.secret("qBittorrent 连接", a.Downloaders.QBit, b.Downloaders.QBit)
	c.secret("aria2 连接", a.Downloaders.Aria2, b.Downloaders.Aria2)
	c.add("蜜柑域名", a.MikanDomain, b.MikanDomain)
	c.add("检测间隔", fmt.Sprintf("%d 分钟", a.PollMinutes), fmt.Sprintf("%d 分钟", b.PollMinutes))
	c.add("全局排除词", strings.Join(a.GlobalExcludes, " "), strings.Join(b.GlobalExcludes, " "))
	c.secret("bgm token", a.BgmToken, b.BgmToken)
	c.secret("TMDB key", a.TmdbKey, b.TmdbKey)
	c.secret("代理", a.Proxy, b.Proxy)
	c.add("自动跳过片头片尾", onOff(a.AutoSkip), onOff(b.AutoSkip))
	return c
}

func prefsChanges(a, b *store.Work) changes {
	rng := func(w *store.Work) string {
		end := func(v float64) string {
			if v == 0 {
				return "不限"
			}
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
		return end(w.AutoEpFrom) + "–" + end(w.AutoEpTo)
	}
	var c changes
	c.add("显示名", a.TitleCN, b.TitleCN)
	c.add("偏好字幕组", a.SubgroupPref, b.SubgroupPref)
	c.add("自动下载", onOff(a.AutoDownload), onOff(b.AutoDownload))
	c.add("自动下载集数", rng(a), rng(b))
	c.add("排除词", strings.Join(a.Excludes, " "), strings.Join(b.Excludes, " "))
	return c
}

func skipName(kind string) string {
	if kind == "op" {
		return "片头"
	}
	return "片尾"
}

func transcodeChanges(a, b media.TranscodeConfig) changes {
	var c changes
	c.add("转换成", a.Target, b.Target)
	for _, f := range media.SourceFormats {
		c.add(f+" 规则", a.Rules[f], b.Rules[f])
	}
	c.add("默认画质", a.DefaultQuality, b.DefaultQuality)
	for i := range b.Qualities {
		if i < len(a.Qualities) {
			c.add("画质 "+b.Qualities[i].ID, tierText(a.Qualities[i]), tierText(b.Qualities[i]))
		}
	}
	c.add("硬件加速", a.Hwaccel, b.Hwaccel)
	c.add("编码速度", a.Preset, b.Preset)
	c.add("线程数", a.Threads, b.Threads)
	c.add("音频码率", a.AudioKbps, b.AudioKbps)
	c.add("缓存上限 GB", a.CacheLimitGB, b.CacheLimitGB)
	return c
}

func tierText(q media.Quality) string {
	if !q.Enabled {
		return "关"
	}
	return fmt.Sprintf("%d kbps", q.VideoKbps)
}
