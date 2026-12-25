// tracereport 分析 ANICAMP_TRACE 记下的步骤：
//
//	go run ./cmd/tracereport trace.jsonl                          按操作聚合关键路径
//	go run ./cmd/tracereport -swimlane out.html trace.jsonl       每个操作画耗时居中那次的泳道图
//	go run ./cmd/tracereport -swimlane out.html -flow 首页 改前=a.jsonl 改后=b.jsonl   上下对比，同一把时间尺
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
)

type span struct {
	Trace  string         `json:"trace"`
	ID     string         `json:"id"`
	Parent string         `json:"parent"`
	Name   string         `json:"name"`
	Start  int64          `json:"start"`
	End    int64          `json:"end"`
	Attrs  map[string]any `json:"attrs"`

	children []*span
	self     []interval // 这一步自己落在关键路径上的时间
}

type interval struct{ from, to int64 }

func (s *span) dur() int64 { return s.End - s.Start }

func (s *span) critical() (sum int64) {
	for _, i := range s.self {
		sum += i.to - i.from
	}
	return sum
}

func (s *span) walk(fn func(*span)) {
	fn(s)
	for _, c := range s.children {
		c.walk(fn)
	}
}

func main() {
	flow := flag.String("flow", "", "只看名字里含这个词的操作，多个用逗号隔开")
	swimlane := flag.String("swimlane", "", "把耗时居中的那次画成泳道图，写到这个 HTML")
	top := flag.Int("top", 12, "每个操作列几个步骤")
	flag.Parse()
	groups := map[string][]string{} // 对比用的标签 → 文件
	var labels []string
	for _, arg := range flag.Args() {
		label, path, ok := strings.Cut(arg, "=")
		if !ok {
			label, path = "", arg
		}
		if groups[label] == nil {
			labels = append(labels, label)
		}
		groups[label] = append(groups[label], path)
	}
	var panels []panel
	for _, label := range labels {
		flows, names, err := collect(groups[label], strings.Split(*flow, ","))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, n := range names {
			if *swimlane != "" {
				panels = append(panels, newPanel(label, middle(flows[n])))
			} else {
				report(strings.TrimSpace(label+" "+n), flows[n], *top)
			}
		}
	}
	if *swimlane != "" {
		if err := writeSwimlanes(*swimlane, panels); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// collect 读出一组文件里的操作，按名字归类，并标好各自的关键路径。
func collect(paths, want []string) (flows map[string][]*span, names []string, err error) {
	roots, err := load(paths)
	if err != nil {
		return nil, nil, err
	}
	flows = map[string][]*span{}
	for _, r := range roots {
		if !slices.ContainsFunc(want, func(w string) bool { return strings.Contains(r.Name, w) }) {
			continue
		}
		markCritical(r, r.Start, r.End)
		if flows[r.Name] == nil {
			names = append(names, r.Name)
		}
		flows[r.Name] = append(flows[r.Name], r)
	}
	sort.Strings(names)
	return flows, names, nil
}

// load 读完所有文件再拼成树（页面和服务端各写各的文件，但属于同一棵），返回各棵树的根。
func load(paths []string) ([]*span, error) {
	var all []*span
	for _, path := range paths {
		spans, err := read(path)
		if err != nil {
			return nil, err
		}
		all = append(all, spans...)
	}
	byID := map[string]*span{}
	for _, s := range all {
		byID[s.Trace+s.ID] = s
	}
	var roots []*span
	for _, s := range all {
		if p := byID[s.Trace+s.Parent]; p != nil && s.Parent != "" {
			p.children = append(p.children, s)
		} else {
			roots = append(roots, s)
		}
	}
	for _, r := range roots {
		nestRequests(r)
	}
	return roots, nil
}

func read(path string) ([]*span, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []*span
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		s := &span{}
		if err := json.Unmarshal(sc.Bytes(), s); err != nil {
			return nil, fmt.Errorf("%s 里有一行读不懂：%w", path, err)
		}
		out = append(out, s)
	}
	return out, sc.Err()
}

// 页面那边记的步骤名以它们开头（见 nestRequests）。
const (
	browserPrefix = "浏览器"
	videoPrefix   = "浏览器 视频"
)

// nestRequests 理清页面与服务端步骤的从属关系：两边记的都直接挂在根下面。
//   - 服务端收到的请求，按地址和时间挂到页面上对应的那次请求下；
//   - 视频请求挂到它开始时所处的播放阶段下，否则阶段会把请求盖住。
func nestRequests(p *span) {
	const skew = 3000 // 浏览器与服务端时钟的误差
	var keep []*span
	for _, c := range p.children {
		host := p
		url, _ := c.Attrs["url"].(string)
		isPage := strings.HasPrefix(c.Name, browserPrefix)
		for _, b := range p.children {
			switch {
			case b == c || url == "" || !strings.HasPrefix(b.Name, browserPrefix):
			case !isPage && b.Attrs["url"] == url && b.Start <= c.Start+skew && b.End+skew >= c.End:
				host = b
			case isPage && isMedia(url) && strings.HasPrefix(b.Name, videoPrefix) && b.Start <= c.Start+skew && c.Start < b.End:
				host = b
			}
		}
		if host == p {
			keep = append(keep, c)
			continue
		}
		host.children = append(host.children, c)
	}
	p.children = keep
}

func isMedia(url string) bool {
	return strings.Contains(url, "/stream") || strings.Contains(url, "/hls/")
}

// markCritical 从终点往回走：每次取最晚结束的子步骤，它前面没有子步骤盖住的时间算自己的。
func markCritical(s *span, from, to int64) {
	kids := append([]*span(nil), s.children...)
	sort.SliceStable(kids, func(i, j int) bool { return kids[i].End > kids[j].End })
	at := to
	for _, c := range kids {
		end := min(c.End, at)
		start := max(c.Start, from)
		if end <= start {
			continue
		}
		if end < at {
			s.self = append(s.self, interval{end, at})
		}
		markCritical(c, start, end)
		at = start
	}
	if at > from {
		s.self = append(s.self, interval{from, at})
	}
}

func middle(rs []*span) *span {
	sorted := append([]*span(nil), rs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].dur() < sorted[j].dur() })
	return sorted[len(sorted)/2]
}

func ms(us int64) float64 { return float64(us) / 1000 }

func report(name string, rs []*span, top int) {
	type row struct {
		name        string
		crit, total int64
		hits, count int
	}
	rows := map[string]*row{}
	var sum int64
	for _, r := range rs {
		sum += r.dur()
		r.walk(func(s *span) {
			label := s.Name
			if len(s.children) > 0 {
				label += "（自身）"
			}
			w := rows[label]
			if w == nil {
				w = &row{name: label}
				rows[label] = w
			}
			w.count++
			w.total += s.dur()
			if c := s.critical(); c > 0 {
				w.crit += c
				w.hits++
			}
		})
	}
	n := len(rs)
	list := make([]*row, 0, len(rows))
	for _, w := range rows {
		list = append(list, w)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].crit > list[j].crit })
	fmt.Printf("\n## %s  %d 次，中位 %.1f ms\n", name, n, ms(middle(rs).dur()))
	fmt.Printf("%8s %6s %9s %9s  %s\n", "关键路径", "占比", "在路径上", "共执行", "步骤")
	for i, w := range list {
		if i >= top || w.crit*200 < sum {
			break
		}
		fmt.Printf("%7.1fms %5.1f%% %7.1f次 %7.1f次  %s\n", ms(w.crit)/float64(n), float64(w.crit)*100/float64(sum),
			float64(w.hits)/float64(n), float64(w.count)/float64(n), w.name)
	}
	serial(rs)
}

// serial 找「同一个父步骤下一个接一个跑」的子步骤：全部并行最多能省下多少。有没有先后依赖要人来判断。
func serial(rs []*span) {
	type group struct {
		sum, longest int64
		steps, seen  int
		kinds        map[string]int
	}
	groups := map[string]*group{}
	for _, r := range rs {
		r.walk(func(p *span) {
			var on []*span
			var sum, longest int64
			for _, c := range p.children {
				if d := c.critical() + childCritical(c); d > 0 {
					on = append(on, c)
					sum += d
					longest = max(longest, d)
				}
			}
			if len(on) < 2 {
				return
			}
			g := groups[p.Name]
			if g == nil {
				g = &group{kinds: map[string]int{}}
				groups[p.Name] = g
			}
			g.sum, g.longest, g.steps, g.seen = g.sum+sum, g.longest+longest, g.steps+len(on), g.seen+1
			for _, c := range on {
				g.kinds[c.Name]++
			}
		})
	}
	var names []string
	for k := range groups {
		names = append(names, k)
	}
	save := func(k string) int64 { return groups[k].sum - groups[k].longest }
	sort.Slice(names, func(i, j int) bool { return save(names[i]) > save(names[j]) })
	for i, k := range names {
		if i >= 4 || ms(save(k))/float64(len(rs)) < 1 {
			break
		}
		g := groups[k]
		var kinds []string
		for kind := range g.kinds {
			kinds = append(kinds, kind)
		}
		sort.Slice(kinds, func(i, j int) bool { return g.kinds[kinds[i]] > g.kinds[kinds[j]] })
		if len(kinds) > 4 {
			kinds = append(kinds[:4], "…")
		}
		fmt.Printf("  串行：%s 下 %.1f 步依次跑，全并行最多省 %.1f ms ← %s\n", k,
			float64(g.steps)/float64(g.seen), ms(save(k))/float64(len(rs)), strings.Join(kinds, "、"))
	}
}

func childCritical(s *span) (sum int64) {
	for _, c := range s.children {
		sum += c.critical() + childCritical(c)
	}
	return sum
}
