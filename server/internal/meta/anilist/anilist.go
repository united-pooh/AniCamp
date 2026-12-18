// Package anilist 只做一件事：补精确放送时刻（D3 / D27）。
// bgm 的播出日期只精确到天，深夜档会差几小时；AniList 的 airingSchedule 精确到秒。
package anilist

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

const (
	Endpoint   = "https://graphql.anilist.co"
	SourceName = "AniList"
)

type Client struct {
	hub    *netx.Hub
	status *netx.StatusBoard
}

func New(hub *netx.Hub, status *netx.StatusBoard) *Client { return &Client{hub: hub, status: status} }

// Airing 是某一集的精确放送时刻。
type Airing struct {
	Episode  int       `json:"episode"`
	AiringAt time.Time `json:"airingAt"`
}

const airingQuery = `query ($ids: [Int], $page: Int) {
  Page(page: $page, perPage: 50) {
    pageInfo { hasNextPage }
    media(id_in: $ids, type: ANIME) {
      id
      airingSchedule(perPage: 100) { nodes { episode airingAt } }
    }
  }
}`

// Schedules 批量取 AniList 作品的放送时间表，返回 anilistID → 各集放送时刻。
func (c *Client) Schedules(ctx context.Context, ids []int64) (map[int64][]Airing, error) {
	out := map[int64][]Airing{}
	for start := 0; start < len(ids); start += 50 {
		end := start + 50
		if end > len(ids) {
			end = len(ids)
		}
		var resp struct {
			Data struct {
				Page struct {
					Media []struct {
						ID             int64 `json:"id"`
						AiringSchedule struct {
							Nodes []struct {
								Episode  int   `json:"episode"`
								AiringAt int64 `json:"airingAt"`
							} `json:"nodes"`
						} `json:"airingSchedule"`
					} `json:"media"`
				} `json:"Page"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := c.query(ctx, airingQuery, map[string]any{"ids": ids[start:end], "page": 1}, &resp); err != nil {
			return out, err
		}
		if len(resp.Errors) > 0 {
			return out, fmt.Errorf("AniList：%s", resp.Errors[0].Message)
		}
		for _, m := range resp.Data.Page.Media {
			for _, n := range m.AiringSchedule.Nodes {
				out[m.ID] = append(out[m.ID], Airing{Episode: n.Episode, AiringAt: time.Unix(n.AiringAt, 0).UTC()})
			}
		}
	}
	return out, nil
}

func (c *Client) query(ctx context.Context, q string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.hub.Do(req)
	if err != nil {
		c.status.Report(SourceName, c.hub.Proxy().Enabled(), err)
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		c.status.Report(SourceName, c.hub.Proxy().Enabled(), err)
		return err
	}
	if resp.StatusCode >= 400 {
		err := fmt.Errorf("AniList：HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		c.status.Report(SourceName, c.hub.Proxy().Enabled(), err)
		return err
	}
	c.status.Report(SourceName, c.hub.Proxy().Enabled(), nil)
	return json.Unmarshal(raw, out)
}
