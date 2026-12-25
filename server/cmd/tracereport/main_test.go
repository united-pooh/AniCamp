package main

import (
	"slices"
	"testing"
)

// 根 0–100：A 10–40、B 30–70（与 A 重叠）、C 75–90。
// 关键路径从 100 往回：根自身 90–100、C、根自身 70–75、B 30–70、A 只剩 10–30、根自身 0–10。
func TestMarkCritical(t *testing.T) {
	a := &span{Name: "A", Start: 10, End: 40}
	b := &span{Name: "B", Start: 30, End: 70}
	c := &span{Name: "C", Start: 75, End: 90}
	hidden := &span{Name: "被 B 盖住", Start: 45, End: 60}
	late := &span{Name: "拖到根结束之后", Start: 99, End: 300}
	r := &span{Name: "根", Start: 0, End: 100, children: []*span{a, b, c, hidden, late}}
	markCritical(r, r.Start, r.End)
	for _, x := range []struct {
		s    *span
		want int64
	}{{a, 20}, {b, 40}, {c, 15}, {hidden, 0}, {late, 1}, {r, 24}} {
		if got := x.s.critical(); got != x.want {
			t.Errorf("%s 关键路径 %d，应为 %d", x.s.Name, got, x.want)
		}
	}
	if sum := r.critical() + childCritical(r); sum != r.dur() {
		t.Errorf("各步骤加起来 %d，应等于总耗时 %d", sum, r.dur())
	}
}

func TestNestRequests(t *testing.T) {
	at := func(url string) map[string]any { return map[string]any{"url": url} }
	fetch := &span{Name: "浏览器 请求 /api/home", Start: 1000, End: 9000, Attrs: at("/api/home")}
	home := &span{Name: "GET /api/home", Start: 2000, End: 8000, Attrs: at("/api/home")}
	tasks := &span{Name: "GET /api/tasks", Start: 2000, End: 3000, Attrs: at("/api/tasks")}
	stage := &span{Name: "浏览器 视频：读片头", Start: 9000, End: 20000}
	seg := &span{Name: "浏览器 请求 /hls/seg", Start: 10000, End: 30000, Attrs: at("/hls/seg1")}
	serve := &span{Name: "GET /hls/seg", Start: 11000, End: 29000, Attrs: at("/hls/seg1")}
	r := &span{Name: "打开", Start: 0, End: 30000, children: []*span{fetch, home, tasks, stage, seg, serve}}
	nestRequests(r)
	for _, x := range []struct {
		parent, child *span
	}{{fetch, home}, {r, tasks}, {stage, seg}, {seg, serve}} {
		if !slices.Contains(x.parent.children, x.child) {
			t.Errorf("%q 应该挂在 %q 下", x.child.Name, x.parent.Name)
		}
	}
	if len(r.children) != 3 {
		t.Errorf("根下应剩 3 个直接子步骤，得到 %d", len(r.children))
	}
}

func TestPanelLanes(t *testing.T) {
	ms := func(v int64) int64 { return v * 1000 }
	a := &span{Name: "外部 api.bgm.tv/v0/a", Start: ms(0), End: ms(40)}
	b := &span{Name: "外部 api.bgm.tv/v0/b", Start: ms(10), End: ms(50)}
	c := &span{Name: "外部 api.bgm.tv/v0/c", Start: ms(50), End: ms(90)}
	q := &span{Name: "db GetWork", Start: ms(92), End: ms(95)}
	r := &span{Name: "GET /x", Start: 0, End: ms(100), children: []*span{a, b, c, q}}
	markCritical(r, r.Start, r.End)
	p := newPanel("", r)
	if len(p.Lanes) != 2 || p.Lanes[0].Name != "api.bgm.tv" || p.Lanes[1].Name != "数据库" {
		t.Fatalf("泳道 = %+v", p.Lanes)
	}
	// a、b 重叠要错开成两行；c 接在 b 后面，不再另起一行
	if rows := p.Lanes[0].Rows; len(rows) != 2 || len(rows[0])+len(rows[1]) != 3 {
		t.Errorf("外部站点那条道 = %+v，应是两行三条", rows)
	}
	var sum int64
	for _, b := range p.Path {
		sum += b.To - b.From
	}
	if sum != r.dur() {
		t.Errorf("关键路径那条道加起来 %d，应等于总耗时 %d", sum, r.dur())
	}
}
