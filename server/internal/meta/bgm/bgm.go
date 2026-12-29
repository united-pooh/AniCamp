// Package bgm 是 bgm.tv 元数据源（D3 主源）与账号同步接口（A5 / D16）。
//
// 端点依据官方 open-api/v0.yaml（2026-12-17 拉取核对，2026-12-18 实测 /calendar 与 /v0/episodes 可用）：
//
//	GET  /calendar                                      每日放送（legacy 公共接口）
//	GET  /v0/subjects/{id}                              条目
//	GET  /v0/subjects/{id}/subjects                     关联条目
//	GET  /v0/episodes?subject_id=&limit=&offset=        章节（分页，limit ≤ 200）
//	POST /v0/search/subjects                            条目搜索（实验性）
//	GET  /v0/me                                         当前 token 对应的用户
//	GET  /v0/users/{username}/collections               用户收藏
//	POST /v0/users/-/collections/{subject_id}           新增或修改条目收藏
//	PATCH /v0/users/-/collections/{subject_id}/episodes 批量修改章节收藏
package bgm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/netx"
)

const DefaultBaseURL = "https://api.bgm.tv"

// subjectAnime 是 bgm 条目类型里的「动画」。
const subjectAnime = 2

// SourceName 是 netx.StatusBoard 里的数据源名。
const SourceName = "bgm.tv"

type Client struct {
	BaseURL   string
	UserAgent string
	hub       *netx.Hub
	status    *netx.StatusBoard
	token     func() string
}

func New(hub *netx.Hub, status *netx.StatusBoard, token func() string) *Client {
	return &Client{
		BaseURL:   DefaultBaseURL,
		UserAgent: "AniCamp/0.3 (self-hosted anime hub)",
		hub:       hub,
		status:    status,
		token:     token,
	}
}

func (c *Client) Name() string { return SourceName }

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != nil {
		if t := strings.TrimSpace(c.token()); t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
		}
	}
	resp, err := c.hub.Do(req)
	if err != nil {
		c.status.Report(SourceName, c.hub.Proxy().Enabled(), err)
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		c.status.Report(SourceName, c.hub.Proxy().Enabled(), err)
		return err
	}
	if resp.StatusCode >= 400 {
		err := &HTTPError{Path: path, Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
		// 404 是条目不存在之类的业务结果，不算数据源故障。
		if resp.StatusCode != http.StatusNotFound {
			c.status.Report(SourceName, c.hub.Proxy().Enabled(), err)
		}
		return err
	}
	c.status.Report(SourceName, c.hub.Proxy().Enabled(), nil)
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

type HTTPError struct {
	Path   string
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	body := e.Body
	if len(body) > 200 {
		body = body[:200]
	}
	return fmt.Sprintf("bgm %s：HTTP %d %s", e.Path, e.Status, body)
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

func (c *Client) Subject(ctx context.Context, id int64) (*meta.Subject, error) {
	var s meta.Subject
	if err := c.get(ctx, "/v0/subjects/"+strconv.FormatInt(id, 10), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// Search 按名字搜动画，最像的在前，别名也算。
// bgm 会把只沾一个字的也排进来（搜「魂环」带出整个银魂），有名字里真带这几个字的就只留它们。
func (c *Client) Search(ctx context.Context, keyword string, limit int) ([]meta.Subject, error) {
	var page struct {
		Data []meta.Subject `json:"data"`
	}
	body := map[string]any{"keyword": keyword, "sort": "match", "filter": map[string]any{"type": []int{subjectAnime}}}
	if err := c.do(ctx, http.MethodPost, "/v0/search/subjects?limit="+strconv.Itoa(limit), body, &page); err != nil {
		return nil, err
	}
	want := meta.LettersAndDigits(keyword)
	named := slices.DeleteFunc(slices.Clone(page.Data), func(s meta.Subject) bool {
		return !slices.ContainsFunc(s.Names(), func(n string) bool { return strings.Contains(meta.LettersAndDigits(n), want) })
	})
	if len(named) > 0 {
		return named, nil
	}
	return page.Data, nil
}

type pagedEpisodes struct {
	Total  int            `json:"total"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
	Data   []meta.Episode `json:"data"`
}

func (c *Client) Episodes(ctx context.Context, subjectID int64) ([]meta.Episode, error) {
	const limit = 200
	var out []meta.Episode
	for offset := 0; ; offset += limit {
		q := url.Values{
			"subject_id": {strconv.FormatInt(subjectID, 10)},
			"limit":      {strconv.Itoa(limit)},
			"offset":     {strconv.Itoa(offset)},
		}
		var page pagedEpisodes
		if err := c.get(ctx, "/v0/episodes?"+q.Encode(), &page); err != nil {
			return nil, err
		}
		out = append(out, page.Data...)
		if len(page.Data) < limit || len(out) >= page.Total {
			break
		}
	}
	return out, nil
}

func (c *Client) Relations(ctx context.Context, subjectID int64) ([]meta.Relation, error) {
	var raw []struct {
		ID       int64       `json:"id"`
		Type     int         `json:"type"`
		Name     string      `json:"name"`
		NameCN   string      `json:"name_cn"`
		Images   meta.Images `json:"images"`
		Relation string      `json:"relation"`
	}
	if err := c.get(ctx, "/v0/subjects/"+strconv.FormatInt(subjectID, 10)+"/subjects", &raw); err != nil {
		return nil, err
	}
	out := make([]meta.Relation, 0, len(raw))
	for _, r := range raw {
		out = append(out, meta.Relation{
			Subject:  meta.SlimSubject{ID: r.ID, Type: r.Type, Name: r.Name, NameCN: r.NameCN, Images: r.Images},
			Relation: r.Relation,
		})
	}
	return out, nil
}

func (c *Client) Calendar(ctx context.Context) ([]meta.CalendarDay, error) {
	var out []meta.CalendarDay
	if err := c.get(ctx, "/calendar", &out); err != nil {
		return nil, err
	}
	return out, nil
}

var _ meta.Provider = (*Client)(nil)

// ---- 账号同步（A5 / D16）----

type Me struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

func (c *Client) Me(ctx context.Context) (*Me, error) {
	var me Me
	if err := c.get(ctx, "/v0/me", &me); err != nil {
		return nil, err
	}
	return &me, nil
}

// UserCollection 是用户的一条条目收藏。Type：1 想看 / 2 看过 / 3 在看 / 4 搁置 / 5 抛弃。
type UserCollection struct {
	SubjectID int64 `json:"subject_id"`
	Type      int   `json:"type"`
	EpStatus  int   `json:"ep_status"`
	Subject   struct {
		Name   string      `json:"name"`
		NameCN string      `json:"name_cn"`
		Images meta.Images `json:"images"`
	} `json:"subject"`
}

func (c *Client) Collections(ctx context.Context, username string) ([]UserCollection, error) {
	const limit = 100
	var out []UserCollection
	for offset := 0; ; offset += limit {
		q := url.Values{
			"subject_type": {"2"},
			"limit":        {strconv.Itoa(limit)},
			"offset":       {strconv.Itoa(offset)},
		}
		var page struct {
			Total int              `json:"total"`
			Data  []UserCollection `json:"data"`
		}
		if err := c.get(ctx, "/v0/users/"+url.PathEscape(username)+"/collections?"+q.Encode(), &page); err != nil {
			return nil, err
		}
		out = append(out, page.Data...)
		if len(page.Data) < limit || len(out) >= page.Total {
			break
		}
	}
	return out, nil
}

func (c *Client) SetCollection(ctx context.Context, subjectID int64, typ int) error {
	return c.do(ctx, http.MethodPost, "/v0/users/-/collections/"+strconv.FormatInt(subjectID, 10),
		map[string]any{"type": typ}, nil)
}

// MarkEpisodes 把若干章节标成看过（type 2）或取消（type 0）。
func (c *Client) MarkEpisodes(ctx context.Context, subjectID int64, episodeIDs []int64, typ int) error {
	if len(episodeIDs) == 0 {
		return nil
	}
	return c.do(ctx, http.MethodPatch, "/v0/users/-/collections/"+strconv.FormatInt(subjectID, 10)+"/episodes",
		map[string]any{"episode_id": episodeIDs, "type": typ}, nil)
}

// CollectionType 与本地收藏状态的互转。
func CollectionType(status string) int {
	switch status {
	case "wish":
		return 1
	case "collect":
		return 2
	case "doing":
		return 3
	case "on_hold":
		return 4
	case "dropped":
		return 5
	}
	return 0
}

func CollectionStatus(typ int) string {
	switch typ {
	case 1:
		return "wish"
	case 2:
		return "collect"
	case 3:
		return "doing"
	case 4:
		return "on_hold"
	case 5:
		return "dropped"
	}
	return ""
}

// ---- 人物 / 角色（B1；作品页详情区 staff、cast，人物页）----

type Person struct {
	ID       int64       `json:"id"`
	Name     string      `json:"name"`
	Type     int         `json:"type"`     // 1 个人 / 2 公司 / 3 组合
	Relation string      `json:"relation"` // 导演 / 系列构成 / 人物设定 …
	Images   meta.Images `json:"images"`
}

type Character struct {
	ID       int64       `json:"id"`
	Name     string      `json:"name"`
	Relation string      `json:"relation"` // 主角 / 配角 / 客串
	Images   meta.Images `json:"images"`
	Actors   []struct {
		ID     int64       `json:"id"`
		Name   string      `json:"name"`
		Type   int         `json:"type"`
		Images meta.Images `json:"images"`
	} `json:"actors"`
}

// Profile 是单独查一个人或一个角色时的资料，名字的中文写法和别名都在信息框里。
type Profile struct {
	ID      int64              `json:"id"`
	Name    string             `json:"name"`
	Type    int                `json:"type"`
	Images  meta.Images        `json:"images"`
	Infobox []meta.InfoboxItem `json:"infobox"`
	Stat    struct {
		Collects int `json:"collects"`
	} `json:"stat"`
}

// PersonRole 是某人在某部作品里配的一个角色。
type PersonRole struct {
	ID            int64       `json:"id"`
	Name          string      `json:"name"`
	Images        meta.Images `json:"images"`
	Staff         string      `json:"staff"` // 主角 / 配角 / 客串
	SubjectID     int64       `json:"subject_id"`
	SubjectType   int         `json:"subject_type"`
	SubjectName   string      `json:"subject_name"`
	SubjectNameCN string      `json:"subject_name_cn"`
}

// PersonWork 是某人担任制作人员的一部作品，每个职位一条。
type PersonWork struct {
	ID     int64  `json:"id"`
	Type   int    `json:"type"`
	Name   string `json:"name"`
	NameCN string `json:"name_cn"`
	Staff  string `json:"staff"` // 导演 / 脚本 …
	Image  string `json:"image"`
}

func (c *Client) Persons(ctx context.Context, subjectID int64) ([]Person, error) {
	var out []Person
	err := c.get(ctx, "/v0/subjects/"+strconv.FormatInt(subjectID, 10)+"/persons", &out)
	return out, err
}

func (c *Client) Characters(ctx context.Context, subjectID int64) ([]Character, error) {
	var out []Character
	err := c.get(ctx, "/v0/subjects/"+strconv.FormatInt(subjectID, 10)+"/characters", &out)
	return out, err
}

func (c *Client) Person(ctx context.Context, id int64) (*Profile, error) {
	var out Profile
	if err := c.get(ctx, "/v0/persons/"+strconv.FormatInt(id, 10), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Character(ctx context.Context, id int64) (*Profile, error) {
	var out Profile
	if err := c.get(ctx, "/v0/characters/"+strconv.FormatInt(id, 10), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PersonCharacters(ctx context.Context, id int64) ([]PersonRole, error) {
	var out []PersonRole
	err := c.get(ctx, "/v0/persons/"+strconv.FormatInt(id, 10)+"/characters", &out)
	return out, err
}

func (c *Client) PersonSubjects(ctx context.Context, id int64) ([]PersonWork, error) {
	var out []PersonWork
	err := c.get(ctx, "/v0/persons/"+strconv.FormatInt(id, 10)+"/subjects", &out)
	return out, err
}
