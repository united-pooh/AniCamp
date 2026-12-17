// Package meta 是元数据统一层（B1）。
//
// 字段形状以 bgm.tv v0 为准（主源），其它源（AniList / TMDB）适配成同一形状，
// 调用方不关心数据来自哪一家。
package meta

import (
	"context"
	"strings"
)

type Images struct {
	Large  string `json:"large"`
	Common string `json:"common"`
	Medium string `json:"medium"`
	Small  string `json:"small"`
	Grid   string `json:"grid"`
}

type Rating struct {
	Score float64 `json:"score"`
	Total int     `json:"total"`
	Rank  int     `json:"rank"`
}

type Tag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Subject 是条目（作品）。
type Subject struct {
	ID            int64    `json:"id"`
	Type          int      `json:"type"`
	Name          string   `json:"name"`
	NameCN        string   `json:"name_cn"`
	Summary       string   `json:"summary"`
	Date          string   `json:"date"`
	Platform      string   `json:"platform"`
	Images        Images   `json:"images"`
	Eps           int      `json:"eps"`
	TotalEpisodes int      `json:"total_episodes"`
	Rating        Rating   `json:"rating"`
	Tags          []Tag    `json:"tags"`
	MetaTags      []string `json:"meta_tags"`
}

// Episode 是章节表条目。type 沿用 bgm EpType：0 本篇 / 1 特别篇 / 2 OP / 3 ED / 4 PV。
type Episode struct {
	ID              int64   `json:"id"`
	Type            int     `json:"type"`
	Name            string  `json:"name"`
	NameCN          string  `json:"name_cn"`
	Sort            float64 `json:"sort"`
	Ep              float64 `json:"ep"`
	Airdate         string  `json:"airdate"`
	Duration        string  `json:"duration"`
	DurationSeconds int     `json:"duration_seconds"`
	Desc            string  `json:"desc"`
}

type SlimSubject struct {
	ID     int64  `json:"id"`
	Type   int    `json:"type"`
	Name   string `json:"name"`
	NameCN string `json:"name_cn"`
	Images Images `json:"images"`
}

type Relation struct {
	Subject  SlimSubject `json:"subject"`
	Relation string      `json:"relation"`
}

type CalendarItem struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	NameCN     string `json:"name_cn"`
	AirDate    string `json:"air_date"`
	AirWeekday int    `json:"air_weekday"`
	Images     Images `json:"images"`
	Rating     Rating `json:"rating"`
	Rank       int    `json:"rank"`
}

type CalendarWeekday struct {
	ID int    `json:"id"`
	CN string `json:"cn"`
	EN string `json:"en"`
	JA string `json:"ja"`
}

type CalendarDay struct {
	Weekday CalendarWeekday `json:"weekday"`
	Items   []CalendarItem  `json:"items"`
}

type Provider interface {
	Name() string
	Subject(ctx context.Context, id int64) (*Subject, error)
	Episodes(ctx context.Context, subjectID int64) ([]Episode, error)
	Relations(ctx context.Context, subjectID int64) ([]Relation, error)
	Calendar(ctx context.Context) ([]CalendarDay, error)
}

// NormalizeRelation 把各源的关联类型归一成 sequel / prequel / other。
func NormalizeRelation(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "续集", "sequel":
		return "sequel"
	case "前传", "prequel":
		return "prequel"
	default:
		return "other"
	}
}
