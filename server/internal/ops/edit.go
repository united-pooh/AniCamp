package ops

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
)

const (
	MaxEdits   = 100
	maxTitle   = 200
	maxSummary = 5000
)

// Edit 改一部作品或一集的标题、简介。nil = 不动，空串 = 恢复成 bgm 的内容。
type Edit struct {
	Kind    string
	ID      int64
	Title   *string
	Summary *string
}

func (s *Service) UpdateMetadata(op Op, edits []Edit) (*Result, error) {
	return s.change(op, func(e *edit) error {
		if len(edits) == 0 {
			return errors.New("没有要改的内容")
		}
		if len(edits) > MaxEdits {
			return fmt.Errorf("一次最多改 %d 项，这次有 %d 项", MaxEdits, len(edits))
		}
		seen := map[string]bool{}
		for i, it := range edits {
			key := fmt.Sprintf("%s-%d", it.Kind, it.ID)
			if seen[key] {
				return fmt.Errorf("第 %d 项重复了：同一个对象一次只写一项", i+1)
			}
			seen[key] = true
			if it.Title == nil && it.Summary == nil {
				return fmt.Errorf("第 %d 项没有写要改的标题或简介", i+1)
			}
			for _, f := range []struct {
				field string
				value *string
			}{{store.FieldTitle, it.Title}, {store.FieldSummary, it.Summary}} {
				if f.value == nil {
					continue
				}
				value := strings.TrimSpace(*f.value)
				if err := checkText(f.field, value); err != nil {
					return fmt.Errorf("第 %d 项：%w", i+1, err)
				}
				if err := e.setText(it.Kind, it.ID, f.field, value); err != nil {
					return fmt.Errorf("第 %d 项：%w", i+1, err)
				}
			}
		}
		return nil
	})
}

func checkText(field, value string) error {
	limit := maxSummary
	if field == store.FieldTitle {
		limit = maxTitle
		if strings.ContainsAny(value, "\r\n") {
			return errors.New("标题不能换行")
		}
	}
	if n := utf8.RuneCountInString(value); n > limit {
		return fmt.Errorf("%s太长：%d 字，最多 %d 字", FieldName(field), n, limit)
	}
	// 「***」是工具结果里被抹掉的部分，写回来就把原文弄丢了
	if strings.Contains(value, "***") || logx.Redact(value) != value {
		return fmt.Errorf("%s里有像密钥或被抹掉的文字，没有写入", FieldName(field))
	}
	return nil
}

// FieldName 是界面和日志里用的叫法。
func FieldName(field string) string {
	switch field {
	case store.FieldTitle:
		return "标题"
	case store.FieldSummary:
		return "简介"
	case store.FieldMikan:
		return "蜜柑番剧"
	case store.FieldSeries:
		return "系列"
	}
	return field
}

// ChangeName 是这一项改动在日志里的叫法，比如「修改剧集标题」。
func ChangeName(c store.Change) string {
	switch {
	case c.Field == store.FieldMikan:
		return "更换蜜柑番剧"
	case c.Field == store.FieldSeries:
		return "修改所属系列"
	case c.Kind == store.KindEpisode:
		return "修改剧集" + FieldName(c.Field)
	}
	return "修改作品" + FieldName(c.Field)
}

// ChangeText 是「标题 空 → 出发」，长文字截短。
func ChangeText(c store.Change) string {
	show := func(v string) string {
		if v == "" {
			return "空"
		}
		return Clip(strings.Join(strings.Fields(v), " "))
	}
	return fmt.Sprintf("%s %s → %s", FieldName(c.Field), show(c.Before), show(c.After))
}

// Clip 把长文字截到 200 字，日志和工具结果里用；完整内容在修改记录里。
func Clip(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

func (e *edit) setText(kind string, id int64, field, value string) error {
	name, before, err := e.text(kind, id, field)
	if err != nil {
		return err
	}
	raw, err := e.st.GetOverride(kind, id, field)
	if err != nil {
		return err
	}
	if value == raw || raw == "" && value == before {
		e.res.Unchanged++
		return nil
	}
	if err := e.st.SetOverride(kind, id, field, value); err != nil {
		return err
	}
	_, after, err := e.text(kind, id, field)
	if err != nil {
		return err
	}
	e.add(store.Change{
		Kind: kind, ObjectID: id, Object: name, Field: field,
		Before: meta.PlainText(before), After: meta.PlainText(after), Restore: toJSON(raw), Applied: toJSON(value),
	})
	return nil
}

// text 返回对象的名字和这一项现在显示的内容。
func (e *edit) text(kind string, id int64, field string) (name, value string, err error) {
	var title, summary string
	switch kind {
	case store.KindWork:
		w, err := e.work(id)
		if err != nil {
			return "", "", err
		}
		name, title, summary = w.Name(), w.TitleCN, w.Summary
	case store.KindEpisode:
		ep, err := e.st.GetEpisode(id)
		if errors.Is(err, store.ErrNotFound) {
			return "", "", fmt.Errorf("没有编号 %d 的剧集", id)
		}
		if err != nil {
			return "", "", err
		}
		w, err := e.work(ep.WorkID)
		if err != nil {
			return "", "", err
		}
		name, title, summary = w.Name()+" · "+store.EpisodeName(ep.Type, ep.EpNo), ep.Title, ep.Summary
	default:
		return "", "", fmt.Errorf("不认识的对象「%s」，只能是 work 或 episode", kind)
	}
	if field == store.FieldTitle {
		return name, title, nil
	}
	return name, summary, nil
}

func (e *edit) work(id int64) (*store.Work, error) {
	w, err := e.st.GetWork(id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("没有编号 %d 的作品", id)
	}
	return w, err
}

// ---- 蜜柑对应 ----

type mikanState struct {
	ID         int64                   `json:"id"`
	State      string                  `json:"state"`
	Candidates []store.SourceCandidate `json:"candidates,omitempty"`
	Error      string                  `json:"error,omitempty"`
}

func mikanOf(w *store.Work) mikanState {
	return mikanState{ID: w.MikanID, State: w.SourceState, Candidates: w.SourceCandidates, Error: logx.RedactLinks(w.SourceError)}
}

func (m mikanState) text(cands []store.SourceCandidate) string {
	if m.ID == 0 {
		switch m.State {
		case "pending":
			return "待确认"
		case store.SourceByName:
			return "按名字找"
		}
		return ""
	}
	for _, c := range cands {
		if c.MikanID == m.ID {
			return fmt.Sprintf("%s（%d）", c.Title, m.ID)
		}
	}
	return strconv.FormatInt(m.ID, 10)
}

// SetMikan 确认或更换作品对应的蜜柑番剧；mikanID = 0 表示清除对应。
func (s *Service) SetMikan(op Op, workID, mikanID int64) (*Result, error) {
	return s.change(op, func(e *edit) error {
		if mikanID < 0 {
			return errors.New("蜜柑番剧 ID 无效")
		}
		w, err := e.work(workID)
		if err != nil {
			return err
		}
		if w.MikanID == mikanID && (w.SourceState == "ok") == (mikanID > 0) && w.SourceState != "pending" {
			e.res.Unchanged++
			return nil
		}
		return e.setMikan(w, func() error { return source.Confirm(e.st, workID, mikanID) })
	})
}

func (e *edit) setMikan(w *store.Work, apply func() error) error {
	before := mikanOf(w)
	if err := apply(); err != nil {
		return err
	}
	fresh, err := e.work(w.ID)
	if err != nil {
		return err
	}
	after := mikanOf(fresh)
	names := append(before.Candidates, after.Candidates...)
	e.add(store.Change{
		Kind: store.KindWork, ObjectID: w.ID, Object: w.Name(), Field: store.FieldMikan,
		Before: before.text(names), After: after.text(names), Restore: toJSON(before), Applied: toJSON(after),
	})
	if after.ID > 0 {
		e.refreshes = append(e.refreshes, w.ID)
	}
	return nil
}

// ---- 系列归属 ----

// SeriesTarget 说明要把作品放到哪里，三选一。
type SeriesTarget struct {
	ID      int64  // 加入已有系列
	NewName string // 新建系列
	Remove  bool   // 移出现在的系列
}

type seriesState struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Order int    `json:"order"`
}

func seriesOf(w *store.Work) seriesState {
	return seriesState{ID: w.SeriesID, Name: w.SeriesName, Order: w.SortOrder}
}

func (s *Service) AssignSeries(op Op, workIDs []int64, to SeriesTarget) (*Result, error) {
	return s.change(op, func(e *edit) error {
		if len(workIDs) == 0 {
			return errors.New("没有写要改哪些作品")
		}
		if len(workIDs) > MaxEdits {
			return fmt.Errorf("一次最多改 %d 部", MaxEdits)
		}
		to.NewName = strings.TrimSpace(to.NewName)
		set := 0
		for _, on := range []bool{to.ID > 0, to.NewName != "", to.Remove} {
			if on {
				set++
			}
		}
		if set != 1 {
			return errors.New("加入已有系列、新建系列、移出系列，要选且只能选一个")
		}
		target, order := to.ID, 0
		if to.NewName != "" {
			if err := checkText(store.FieldTitle, to.NewName); err != nil {
				return err
			}
			all, err := e.st.ListSeries()
			if err != nil {
				return err
			}
			for _, sr := range all {
				if sr.Name == to.NewName {
					return fmt.Errorf("已经有叫「%s」的系列，编号 %d，直接加入即可", sr.Name, sr.ID)
				}
			}
			if target, err = e.st.CreateSeries(to.NewName); err != nil {
				return err
			}
		}
		if to.ID > 0 {
			if _, err := e.st.GetSeries(to.ID); errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("没有编号 %d 的系列", to.ID)
			} else if err != nil {
				return err
			}
			in, err := e.st.WorksInSeries(to.ID)
			if err != nil {
				return err
			}
			for _, w := range in {
				order = max(order, w.SortOrder)
			}
		}
		seen := map[int64]bool{}
		for _, id := range workIDs {
			if seen[id] {
				return fmt.Errorf("作品 %d 写了两次", id)
			}
			seen[id] = true
			w, err := e.work(id)
			if err != nil {
				return err
			}
			if w.SeriesID == target {
				e.res.Unchanged++
				continue
			}
			next := 0
			if target > 0 {
				order++
				next = order
			}
			if err := e.setSeries(w, target, next); err != nil {
				return err
			}
		}
		return e.st.DeleteEmptySeries()
	})
}

// setSeries 改归属，并锁住两边的系列，免得自动整理又改回去。
func (e *edit) setSeries(w *store.Work, target int64, order int) error {
	before := seriesOf(w)
	if err := e.st.AssignSeries(w.ID, target, order); err != nil {
		return err
	}
	for _, id := range []int64{before.ID, target} {
		if id > 0 {
			if err := e.st.LockSeries(id); err != nil {
				return err
			}
		}
	}
	fresh, err := e.work(w.ID)
	if err != nil {
		return err
	}
	after := seriesOf(fresh)
	e.add(store.Change{
		Kind: store.KindWork, ObjectID: w.ID, Object: w.Name(), Field: store.FieldSeries,
		Before: before.Name, After: after.Name, Restore: toJSON(before), Applied: toJSON(after),
	})
	return nil
}
