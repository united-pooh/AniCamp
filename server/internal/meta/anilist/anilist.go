// Package anilist 是 AniList GraphQL 元数据源（D3：补放送时间表）。
//
// 切片一里它还有一个用途：从 AniList 抓真实当季番组生成演示种子数据
// （本机连不上 bgm.tv，见 memory/gotchas.md）。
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
)

const Endpoint = "https://graphql.anilist.co"

type Media struct {
	ID    int `json:"id"`
	Title struct {
		Romaji  string `json:"romaji"`
		Native  string `json:"native"`
		English string `json:"english"`
	} `json:"title"`
	CoverImage struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
		Color      string `json:"color"`
	} `json:"coverImage"`
	BannerImage  string `json:"bannerImage"`
	Episodes     int    `json:"episodes"`
	Format       string `json:"format"`
	Status       string `json:"status"`
	Season       string `json:"season"`
	SeasonYear   int    `json:"seasonYear"`
	AverageScore int    `json:"averageScore"`
	Popularity   int    `json:"popularity"`
	Genres       []string `json:"genres"`
	Country      string `json:"countryOfOrigin"`
	StartDate    struct {
		Year  int `json:"year"`
		Month int `json:"month"`
		Day   int `json:"day"`
	} `json:"startDate"`
	Studios struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"studios"`
	Relations struct {
		Edges []struct {
			RelationType string `json:"relationType"`
			Node         struct {
				ID    int    `json:"id"`
				Type  string `json:"type"`
				Title struct {
					Romaji string `json:"romaji"`
					Native string `json:"native"`
				} `json:"title"`
				SeasonYear int `json:"seasonYear"`
				Format     string `json:"format"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"relations"`
	Description string `json:"description"`
}

type Client struct {
	HTTP *http.Client
}

func New() *Client { return &Client{HTTP: &http.Client{Timeout: 30 * time.Second}} }

const mediaFields = `
id
title { romaji native english }
coverImage { extraLarge large color }
bannerImage
episodes
format
status
season
seasonYear
averageScore
popularity
genres
countryOfOrigin
startDate { year month day }
studios(isMain: true) { nodes { name } }
relations { edges { relationType(version: 2) node { id type title { romaji native } seasonYear format } } }
description(asHtml: false)
`

type gqlResponse struct {
	Data struct {
		Page struct {
			Media []Media `json:"media"`
		} `json:"Page"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (c *Client) query(ctx context.Context, q string, vars map[string]any) ([]Media, error) {
	body, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("anilist: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out gqlResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out.Errors) > 0 {
		return nil, fmt.Errorf("anilist: %s", out.Errors[0].Message)
	}
	return out.Data.Page.Media, nil
}

// Season 拉取某季番组（按热度倒序）。
func (c *Client) Season(ctx context.Context, season string, year, per int) ([]Media, error) {
	q := `query($season: MediaSeason, $year: Int, $per: Int) {
	  Page(page: 1, perPage: $per) {
	    media(season: $season, seasonYear: $year, type: ANIME, sort: POPULARITY_DESC, isAdult: false) {` + mediaFields + `}
	  }
	}`
	return c.query(ctx, q, map[string]any{"season": season, "year": year, "per": per})
}

// ByIDs 按 id 批量取条目（用于补齐系列里的前传/续集）。
func (c *Client) ByIDs(ctx context.Context, ids []int) ([]Media, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	q := `query($ids: [Int]) {
	  Page(page: 1, perPage: 50) {
	    media(id_in: $ids, type: ANIME) {` + mediaFields + `}
	  }
	}`
	return c.query(ctx, q, map[string]any{"ids": ids})
}
