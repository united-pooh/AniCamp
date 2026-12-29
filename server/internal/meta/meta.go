// Package meta 是元数据统一层（B1）。
//
// 字段形状以 bgm.tv v0 为准（主源），其它源（AniList / TMDB）适配成同一形状，
// 调用方不关心数据来自哪一家。
package meta

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"unicode"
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
	ID            int64         `json:"id"`
	Type          int           `json:"type"`
	Name          string        `json:"name"`
	NameCN        string        `json:"name_cn"`
	Summary       string        `json:"summary"`
	Date          string        `json:"date"`
	Platform      string        `json:"platform"`
	Images        Images        `json:"images"`
	Eps           int           `json:"eps"`
	TotalEpisodes int           `json:"total_episodes"`
	Rating        Rating        `json:"rating"`
	Tags          []Tag         `json:"tags"`
	MetaTags      []string      `json:"meta_tags"`
	Infobox       []InfoboxItem `json:"infobox"`
	Collection    struct {
		Wish    int `json:"wish"`
		Collect int `json:"collect"`
		Doing   int `json:"doing"`
		OnHold  int `json:"on_hold"`
		Dropped int `json:"dropped"`
	} `json:"collection"`
}

// InfoboxItem 是 bgm 条目的 wiki 信息框条目；value 可能是字符串也可能是 [{k?, v}] 数组。
type InfoboxItem struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// InfoboxValue 取信息框里某个键的文本值（数组取第一项）。
func (s *Subject) InfoboxValue(key string) string {
	for _, it := range s.Infobox {
		if it.Key != key {
			continue
		}
		var str string
		if json.Unmarshal(it.Value, &str) == nil {
			return strings.TrimSpace(str)
		}
		var arr []struct {
			V string `json:"v"`
		}
		if json.Unmarshal(it.Value, &arr) == nil && len(arr) > 0 {
			return strings.TrimSpace(arr[0].V)
		}
	}
	return ""
}

// MainEpisodes 是正片集数。TotalEpisodes 把 OP、ED、预告也数进去了，没写正片集数时才用。
func (s *Subject) MainEpisodes() int {
	return cmp.Or(s.Eps, s.TotalEpisodes)
}

// Names 是条目的所有名字：原名、中文名、别名。
func (s *Subject) Names() []string {
	_, aliases := InfoboxNames(s.Infobox)
	return append([]string{s.Name, s.NameCN}, aliases...)
}

// LettersAndDigits 去掉标点、空格和大小写的差别，比较名字用。
func LettersAndDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// InfoboxNames 从人物或角色的信息框里取简体中文名和别名。
func InfoboxNames(items []InfoboxItem) (nameCN string, aliases []string) {
	for _, it := range items {
		var one string
		var many []struct {
			V string `json:"v"`
		}
		if json.Unmarshal(it.Value, &one) != nil {
			_ = json.Unmarshal(it.Value, &many)
		}
		switch it.Key {
		case "简体中文名":
			nameCN = strings.TrimSpace(one)
		case "别名":
			if one = strings.TrimSpace(one); one != "" {
				aliases = append(aliases, one)
			}
			for _, a := range many {
				if v := strings.TrimSpace(a.V); v != "" {
					aliases = append(aliases, v)
				}
			}
		}
	}
	return nameCN, aliases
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
