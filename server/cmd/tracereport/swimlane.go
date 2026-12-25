package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

//go:embed swimlane.html
var swimlanePage string

// 泳道的类别，决定颜色；顺序就是图例和从上到下的顺序。
var laneKinds = []string{"浏览器", "服务端接口", "服务端步骤", "外部站点", "ffmpeg", "数据库"}

type panel struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Dur   int64  `json:"dur"`
	Path  []bar  `json:"path"` // 关键路径：每一刻在等什么
	Lanes []lane `json:"lanes"`
	Steps []step `json:"steps"`
}

type lane struct {
	Name string  `json:"name"`
	Kind int     `json:"kind"`
	Rows [][]bar `json:"rows"` // 同时在跑的错开成几行：行数就是并发数
	from int64
}

type bar struct {
	Name string `json:"n"`
	Kind int    `json:"k"`
	From int64  `json:"s"`
	To   int64  `json:"e"`
	Crit bool   `json:"c,omitempty"`
	Many int    `json:"m,omitempty"` // 太短画不出来的相邻几步合成一条
}

type step struct {
	Name  string `json:"name"`
	Kind  int    `json:"kind"`
	Count int    `json:"count"`
	Crit  int64  `json:"crit"`
	Total int64  `json:"total"`
}

// classify 按占用的资源分道：同一条道里首尾相接就是串行，叠成几行就是并行。
func classify(name string) (kind int, laneName string) {
	first, rest, _ := strings.Cut(name, " ")
	switch first {
	case browserPrefix:
		what, _, _ := strings.Cut(rest, " ")
		what, _, _ = strings.Cut(what, "：")
		return 0, "浏览器 " + what
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return 1, laneKinds[1]
	case "外部":
		host, _, _ := strings.Cut(rest, "/")
		return 3, host
	case "等", "ffmpeg", "ffprobe":
		return 4, name
	case "db":
		return 5, laneKinds[5]
	}
	return 2, name
}

func newPanel(label string, r *span) panel {
	p := panel{Name: r.Name, Label: label, Dur: r.dur()}
	lanes := map[string]*lane{}
	steps := map[string]*step{}
	bars := map[string][]bar{}
	r.walk(func(s *span) {
		kind, laneName := classify(s.Name)
		if s == r {
			kind = -1 // 不属于任何一步的时间
		}
		for _, i := range s.self {
			p.Path = append(p.Path, bar{Name: s.Name, Kind: kind, From: i.from - r.Start, To: i.to - r.Start})
		}
		if s == r || s.Start >= r.End {
			return
		}
		b := bar{Name: s.Name, Kind: kind, From: max(s.Start-r.Start, 0), To: min(s.End, r.End) - r.Start, Crit: s.critical() > 0}
		if lanes[laneName] == nil {
			lanes[laneName] = &lane{Name: laneName, Kind: kind, from: b.From}
		}
		lanes[laneName].from = min(lanes[laneName].from, b.From)
		bars[laneName] = append(bars[laneName], b)
		w := steps[s.Name]
		if w == nil {
			w = &step{Name: s.Name, Kind: kind}
			steps[s.Name] = w
		}
		w.Count++
		w.Crit += s.critical()
		w.Total += s.dur()
	})
	sort.Slice(p.Path, func(i, j int) bool { return p.Path[i].From < p.Path[j].From })
	tiny := p.Dur / 1000
	p.Path = join(p.Path, tiny, func(a, b bar) bool { return a.Name == b.Name })
	for name, l := range lanes {
		l.Rows = pack(join(bars[name], tiny, func(a, b bar) bool { return a.To-a.From < tiny && b.To-b.From < tiny }))
		p.Lanes = append(p.Lanes, *l)
	}
	sort.Slice(p.Lanes, func(i, j int) bool {
		a, b := p.Lanes[i], p.Lanes[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.from != b.from {
			return a.from < b.from
		}
		return a.Name < b.Name
	})
	for _, w := range steps {
		p.Steps = append(p.Steps, *w)
	}
	sort.Slice(p.Steps, func(i, j int) bool {
		if p.Steps[i].Crit != p.Steps[j].Crit {
			return p.Steps[i].Crit > p.Steps[j].Crit
		}
		return p.Steps[i].Total > p.Steps[j].Total
	})
	p.Steps = p.Steps[:min(len(p.Steps), 15)]
	return p
}

// join 把挨着的两条合成一条（间隔不超过 gap，且 same 认为可以合）。
func join(bars []bar, gap int64, same func(a, b bar) bool) []bar {
	sort.SliceStable(bars, func(i, j int) bool { return bars[i].From < bars[j].From })
	var out []bar
	for _, b := range bars {
		if n := len(out); n > 0 && b.From-out[n-1].To <= gap && same(out[n-1], b) {
			last := &out[n-1]
			last.To, last.Crit, last.Many = max(last.To, b.To), last.Crit || b.Crit, max(last.Many, 1)+1
			continue
		}
		out = append(out, b)
	}
	return out
}

// pack 把时间上重叠的错开到不同的行。
func pack(bars []bar) [][]bar {
	var rows [][]bar
next:
	for _, b := range bars {
		for i, row := range rows {
			if row[len(row)-1].To <= b.From {
				rows[i] = append(row, b)
				continue next
			}
		}
		rows = append(rows, []bar{b})
	}
	return rows
}

func writeSwimlanes(path string, panels []panel) error {
	data, err := json.Marshal(map[string]any{"kinds": laneKinds, "panels": panels})
	if err != nil {
		return err
	}
	const slot = "/*DATA*/null"
	if !strings.Contains(swimlanePage, slot) {
		return fmt.Errorf("模板里没有数据位")
	}
	return os.WriteFile(path, []byte(strings.Replace(swimlanePage, slot, string(data), 1)), 0o644)
}
