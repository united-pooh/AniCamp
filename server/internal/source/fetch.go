package source

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

// Item 是下载源里的一条发布（一个种子）。
type Item struct {
	Title       string
	Subgroup    string // 源站给的字幕组名（蜜柑页面按字幕组分块）；空时从标题解析
	Infohash    string
	Magnet      string
	TorrentURL  string
	SizeBytes   int64
	PublishedAt time.Time
}

const MikanSourceName = "蜜柑计划"

type fetcher struct {
	hub    *netx.Hub
	status *netx.StatusBoard
}

func (f *fetcher) get(ctx context.Context, sourceName, rawURL string, limit int64) ([]byte, error) {
	return f.getUntil(ctx, sourceName, rawURL, limit, "")
}

// linkError 的文字里链接只留域名，底下的错误仍能用 errors.Is 认出来。
type linkError struct{ error }

func (e linkError) Error() string { return logx.RedactLinks(e.error.Error()) }
func (e linkError) Unwrap() error { return e.error }

// getUntil 跟 get 一样，但读到 stop 出现就断开，不把整页传完（stop 为空时读到 limit 为止）。
// 自定义 RSS 和种子的地址里可能有个人密钥，报错里不带出来；蜜柑的都是公开页面，照原样报。
func (f *fetcher) getUntil(ctx context.Context, sourceName, rawURL string, limit int64, stop string) ([]byte, error) {
	raw, err := f.fetch(ctx, rawURL, limit, stop)
	if err != nil && sourceName != MikanSourceName {
		err = linkError{err}
	}
	f.status.Report(sourceName, f.hub.Proxy().Enabled(), err)
	return raw, err
}

func (f *fetcher) fetch(ctx context.Context, rawURL string, limit int64, stop string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "AniCamp/0.3 (self-hosted anime hub)")
	resp, err := f.hub.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var raw []byte
	if stop == "" {
		raw, err = io.ReadAll(io.LimitReader(resp.Body, limit))
	} else {
		raw, err = readUntil(resp.Body, limit, []byte(stop))
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%s：HTTP %d", rawURL, resp.StatusCode)
	}
	return raw, nil
}

// readUntil 读到 stop 出现或读满 limit 为止。
func readUntil(r io.Reader, limit int64, stop []byte) ([]byte, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 32<<10)
	for int64(buf.Len()) < limit {
		n, err := r.Read(chunk)
		buf.Write(chunk[:n])
		from := max(buf.Len()-n-len(stop), 0) // 只在新读到的部分（连同可能跨块的标记）里找
		if bytes.Contains(buf.Bytes()[from:], stop) {
			break
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// ---- 蜜柑计划 ----

type Mikan struct {
	fetcher
	domain func() string
	scheme string
}

func NewMikan(hub *netx.Hub, status *netx.StatusBoard, domain func() string) *Mikan {
	return &Mikan{fetcher: fetcher{hub: hub, status: status}, domain: domain, scheme: "https"}
}

func (m *Mikan) base() string {
	d := strings.TrimSpace(m.domain())
	if d == "" {
		d = "mikanani.me"
	}
	d = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://"), "/")
	return m.scheme + "://" + d
}

var (
	reMikanGroupBlock = regexp.MustCompile(`<div class="subgroup-text" id="(\d+)">`)
	reMikanGroupLink  = regexp.MustCompile(`<a href="/Home/PublishGroup/\d+"[^>]*>([^<]+)</a>`)
	reMikanGroupText  = regexp.MustCompile(`^\s*([^<]+?)\s*<a href="/RSS/`)
	reMikanRow        = regexp.MustCompile(`(?s)<a class="magnet-link-wrap"[^>]*href="/Home/Episode/([0-9a-fA-F]{40})"[^>]*>(.*?)</a>(.*?)</tr>`)
	reMikanMagnet     = regexp.MustCompile(`data-clipboard-text="(magnet:[^"]+)"`)
	reMikanTorrent    = regexp.MustCompile(`href="(/Download/\d+/[0-9a-fA-F]{40}\.torrent)"`)
	reMikanTD         = regexp.MustCompile(`<td>\s*([^<]*?)\s*</td>`)
	reMikanSearchHit  = regexp.MustCompile(`(?s)<a href="/Home/Bangumi/(\d+)"[^>]*>\s*(?:<span data-src="([^"]*)")?.*?<div class="an-text" title="([^"]*)"`)
	reMikanBgmLink    = regexp.MustCompile(`https?://(?:bgm|bangumi|chii)\.tv/subject/(\d+)`)
	reSize            = regexp.MustCompile(`(?i)^([\d.]+)\s*([KMGT]?B)$`)
)

func cst() *time.Location { return time.FixedZone("CST", 8*3600) }

// Bangumi 抓蜜柑番剧页：按字幕组分块的发布列表（含磁链、种子、大小、时间）。
// 页面解析不出东西时退回该番剧的 RSS（D3：RSS 订阅兜底）。
func (m *Mikan) Bangumi(ctx context.Context, mikanID int64) ([]Item, error) {
	pageURL := fmt.Sprintf("%s/Home/Bangumi/%d", m.base(), mikanID)
	raw, err := m.get(ctx, MikanSourceName, pageURL, 16<<20)
	if err == nil {
		if items := parseMikanPage(string(raw), m.base()); len(items) > 0 {
			return items, nil
		}
	}
	rssURL := fmt.Sprintf("%s/RSS/Bangumi?bangumiId=%d", m.base(), mikanID)
	items, rssErr := m.rss(ctx, rssURL)
	if rssErr != nil {
		if err != nil {
			return nil, err
		}
		return nil, rssErr
	}
	return items, nil
}

func parseMikanPage(page, base string) []Item {
	_, span := trace.Start(context.Background(), "解析蜜柑番剧页", "bytes", len(page))
	defer span.Finish()
	blocks := reMikanGroupBlock.FindAllStringSubmatchIndex(page, -1)
	var out []Item
	for i, b := range blocks {
		end := len(page)
		if i+1 < len(blocks) {
			end = blocks[i+1][0]
		}
		section := page[b[1]:end]
		name := ""
		head := section
		if len(head) > 600 {
			head = head[:600]
		}
		if m := reMikanGroupLink.FindStringSubmatch(head); m != nil {
			name = html.UnescapeString(strings.TrimSpace(m[1]))
		} else if m := reMikanGroupText.FindStringSubmatch(head); m != nil {
			name = html.UnescapeString(strings.TrimSpace(m[1]))
		}
		for _, row := range reMikanRow.FindAllStringSubmatch(section, -1) {
			it := Item{
				Infohash: strings.ToLower(row[1]),
				Title:    html.UnescapeString(strings.TrimSpace(row[2])),
				Subgroup: name,
			}
			rest := row[3]
			if mm := reMikanMagnet.FindStringSubmatch(rest); mm != nil {
				it.Magnet = html.UnescapeString(mm[1])
			} else {
				it.Magnet = "magnet:?xt=urn:btih:" + it.Infohash
			}
			if tm := reMikanTorrent.FindStringSubmatch(rest); tm != nil {
				it.TorrentURL = base + tm[1]
			}
			for _, td := range reMikanTD.FindAllStringSubmatch(rest, -1) {
				v := strings.TrimSpace(td[1])
				if n := parseSize(v); n > 0 && it.SizeBytes == 0 {
					it.SizeBytes = n
				} else if t, err := time.ParseInLocation("2006/01/02 15:04", v, cst()); err == nil {
					it.PublishedAt = t
				}
			}
			out = append(out, it)
		}
	}
	return out
}

func parseSize(s string) int64 {
	m := reSize.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"B": 1, "KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30, "TB": 1 << 40}[strings.ToUpper(m[2])]
	return int64(f * mult)
}

// Candidate 是蜜柑搜索结果（D25 待确认的候选；媒体库搜不到时也直接列它）。
type Candidate struct {
	MikanID int64  `json:"mikanId"`
	Title   string `json:"title"`
	Cover   string `json:"cover"` // 蜜柑海报的完整地址，经图片中转显示
}

// Search 在蜜柑按名字搜番剧。
func (m *Mikan) Search(ctx context.Context, keyword string) ([]Candidate, error) {
	u := m.base() + "/Home/Search?searchstr=" + url.QueryEscape(keyword)
	// 搜索页后面是整页种子表格（1–2 MB，经代理要一两分钟），番剧列表在它前面
	raw, err := m.getUntil(ctx, MikanSourceName, u, 1<<20, `class="episode-table"`)
	if err != nil {
		return nil, err
	}
	return parseMikanSearch(string(raw), m.base()), nil
}

// SearchReleases 在蜜柑按名字搜发布。刚开播的番蜜柑还没建番剧页，种子往往已经有了。
func (m *Mikan) SearchReleases(ctx context.Context, name string) ([]Item, error) {
	return m.rss(ctx, m.base()+"/RSS/Search?searchstr="+url.QueryEscape(name))
}

func parseMikanSearch(page, base string) []Candidate {
	seen := map[int64]bool{}
	out := []Candidate{}
	for _, hit := range reMikanSearchHit.FindAllStringSubmatch(page, -1) {
		id, _ := strconv.ParseInt(hit[1], 10, 64)
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		c := Candidate{MikanID: id, Title: html.UnescapeString(hit[3])}
		if src := html.UnescapeString(hit[2]); strings.HasPrefix(src, "/") {
			c.Cover = base + src
		}
		out = append(out, c)
	}
	return out
}

// BgmSubject 读蜜柑番剧页上的「Bangumi番组计划链接」，返回对应的 bgm 条目 ID。
func (m *Mikan) BgmSubject(ctx context.Context, mikanID int64) (int64, error) {
	// bgm 链接在番剧信息栏里，后面几百 KB 是各字幕组的发布表，用不上
	raw, err := m.getUntil(ctx, MikanSourceName, fmt.Sprintf("%s/Home/Bangumi/%d", m.base(), mikanID), 4<<20, `id="leftbar-nav-anchor"`)
	if err != nil {
		return 0, err
	}
	id := parseMikanBgmID(string(raw))
	if id == 0 {
		return 0, fmt.Errorf("蜜柑番剧 %d 的页面上没有标出对应的 bgm 条目，没法补海报、简介和章节", mikanID)
	}
	return id, nil
}

func parseMikanBgmID(page string) int64 {
	m := reMikanBgmLink.FindStringSubmatch(page)
	if m == nil {
		return 0
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	return id
}

// OwnsImage 判断图片地址是不是当前蜜柑域名下的（图片中转只放行已知图床）。
func (m *Mikan) OwnsImage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	b, _ := url.Parse(m.base())
	return b != nil && u.Host == b.Host && strings.HasPrefix(u.Path, "/images/")
}

func (m *Mikan) rss(ctx context.Context, u string) ([]Item, error) {
	raw, err := m.get(ctx, MikanSourceName, u, 16<<20)
	if err != nil {
		return nil, err
	}
	return ParseRSS(raw)
}

// ---- 通用 RSS（D29：挂在作品上的自定义 RSS）----

type RSS struct{ fetcher }

func NewRSS(hub *netx.Hub, status *netx.StatusBoard) *RSS {
	return &RSS{fetcher: fetcher{hub: hub, status: status}}
}

// RSSSourceName 是自定义 RSS 在状态面板里的名字（按域名区分）。
func RSSSourceName(feedURL string) string {
	if u, err := url.Parse(feedURL); err == nil && u.Host != "" {
		return "RSS · " + u.Host
	}
	return "RSS"
}

func (r *RSS) Fetch(ctx context.Context, feedURL string) ([]Item, error) {
	raw, err := r.get(ctx, RSSSourceName(feedURL), feedURL, 16<<20)
	if err != nil {
		return nil, err
	}
	return ParseRSS(raw)
}

type rssDoc struct {
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			GUID        string `xml:"guid"`
			PubDate     string `xml:"pubDate"`
			Description string `xml:"description"`
			Enclosure   struct {
				URL    string `xml:"url,attr"`
				Length int64  `xml:"length,attr"`
				Type   string `xml:"type,attr"`
			} `xml:"enclosure"`
			Torrent struct {
				ContentLength int64  `xml:"contentLength"`
				PubDate       string `xml:"pubDate"`
			} `xml:"torrent"`
			// nyaa 等站点的扩展字段
			InfoHash string `xml:"infoHash"`
			Size     string `xml:"size"`
		} `xml:"item"`
	} `xml:"channel"`
}

var reHash40 = regexp.MustCompile(`(?i)\b([0-9a-f]{40})\b`)
var reBtih = regexp.MustCompile(`(?i)btih:([0-9a-z]{32,40})`)

// ParseRSS 解析蜜柑 / 动漫花园 / nyaa 风格的 RSS。
func ParseRSS(raw []byte) ([]Item, error) {
	var doc rssDoc
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("RSS 解析失败：%w", err)
	}
	var out []Item
	for _, x := range doc.Channel.Items {
		it := Item{Title: strings.TrimSpace(html.UnescapeString(x.Title))}
		enc := strings.TrimSpace(x.Enclosure.URL)
		switch {
		case strings.HasPrefix(enc, "magnet:"):
			it.Magnet = enc
		case enc != "":
			it.TorrentURL = enc
		}
		if strings.HasPrefix(strings.TrimSpace(x.Link), "magnet:") && it.Magnet == "" {
			it.Magnet = strings.TrimSpace(x.Link)
		}
		if it.TorrentURL == "" && strings.HasSuffix(strings.ToLower(x.Link), ".torrent") {
			it.TorrentURL = strings.TrimSpace(x.Link)
		}
		switch {
		case x.InfoHash != "":
			it.Infohash = strings.ToLower(x.InfoHash)
		case reBtih.MatchString(it.Magnet):
			it.Infohash = strings.ToLower(reBtih.FindStringSubmatch(it.Magnet)[1])
		case reHash40.MatchString(it.TorrentURL):
			it.Infohash = strings.ToLower(reHash40.FindStringSubmatch(it.TorrentURL)[1])
		case reHash40.MatchString(x.Link):
			it.Infohash = strings.ToLower(reHash40.FindStringSubmatch(x.Link)[1])
		}
		if it.Magnet == "" && len(it.Infohash) == 40 {
			it.Magnet = "magnet:?xt=urn:btih:" + it.Infohash
		}
		it.SizeBytes = x.Torrent.ContentLength
		if it.SizeBytes == 0 {
			it.SizeBytes = x.Enclosure.Length
		}
		if it.SizeBytes == 0 && x.Size != "" {
			it.SizeBytes = parseSize(strings.ReplaceAll(x.Size, "i", ""))
		}
		it.PublishedAt = parseRSSTime(x.Torrent.PubDate, x.PubDate)
		if it.Title == "" || (it.Magnet == "" && it.TorrentURL == "") {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

func parseRSSTime(vals ...string) time.Time {
	layouts := []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "2006-01-02T15:04:05.999", "2006-01-02T15:04:05", time.RFC3339}
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		for _, l := range layouts {
			if t, err := time.ParseInLocation(l, v, cst()); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// FetchTorrent 经数据源客户端下载 .torrent 并解析文件清单。
func FetchTorrent(ctx context.Context, hub *netx.Hub, status *netx.StatusBoard, torrentURL string) (*TorrentInfo, error) {
	f := fetcher{hub: hub, status: status}
	name := MikanSourceName
	if !strings.Contains(torrentURL, "mikan") {
		name = RSSSourceName(torrentURL)
	}
	raw, err := f.get(ctx, name, torrentURL, 8<<20)
	if err != nil {
		return nil, err
	}
	return ParseTorrent(raw)
}
