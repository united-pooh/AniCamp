// Package bgm 是 bgm.tv 元数据源（D3 主源）。
//
// 端点依据官方 open-api/v0.yaml（2026-12-17 拉取核对）：
//
//	GET /v0/subjects/{subject_id}            条目
//	GET /v0/subjects/{subject_id}/subjects   关联条目
//	GET /v0/episodes?subject_id=&type=&limit=&offset   章节（分页，limit ≤ 200）
//	GET /calendar                            每日放送（legacy 公共接口，不在 v0 spec 里）
//
// 认证：Bearer token 可选（不带 token 时看不到 NSFW 与个人收藏）。
//
// ⚠️ 本机到 api.bgm.tv 的连接不通（2026-12-17 实测：DNS 正常、TCP 失败），
// 因此本文件只做了契约层面的实现，尚未真机联调；切片一的数据来自 AniList 种子。
package bgm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/meta"
)

const DefaultBaseURL = "https://api.bgm.tv"

type Client struct {
	BaseURL   string
	Token     string
	UserAgent string
	HTTP      *http.Client
}

func New(token string) *Client {
	return &Client{
		BaseURL:   DefaultBaseURL,
		Token:     token,
		UserAgent: "AniCamp/0.1 (self-hosted anime hub)",
		HTTP:      &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) Name() string { return "bgm.tv" }

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("bgm %s: HTTP %d %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return json.Unmarshal(raw, out)
}

func (c *Client) Subject(ctx context.Context, id int64) (*meta.Subject, error) {
	var s meta.Subject
	if err := c.get(ctx, "/v0/subjects/"+strconv.FormatInt(id, 10), &s); err != nil {
		return nil, err
	}
	return &s, nil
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
	var out []meta.Relation
	if err := c.get(ctx, "/v0/subjects/"+strconv.FormatInt(subjectID, 10)+"/subjects", &out); err != nil {
		return nil, err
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
