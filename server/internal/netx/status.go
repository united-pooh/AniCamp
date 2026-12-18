package netx

import (
	"sort"
	"sync"
	"time"
)

// SourceStatus 是一个数据源最近一次访问的结果，给设置页与首页提示用（G4 / D28）。
type SourceStatus struct {
	Name      string    `json:"name"`
	OK        bool      `json:"ok"`
	Error     string    `json:"error"`
	ViaProxy  bool      `json:"viaProxy"`
	CheckedAt time.Time `json:"checkedAt"`
}

type StatusBoard struct {
	mu   sync.Mutex
	last map[string]SourceStatus
}

func NewStatusBoard() *StatusBoard { return &StatusBoard{last: map[string]SourceStatus{}} }

func (b *StatusBoard) Report(name string, viaProxy bool, err error) {
	st := SourceStatus{Name: name, OK: err == nil, ViaProxy: viaProxy, CheckedAt: time.Now()}
	if err != nil {
		st.Error = err.Error()
	}
	b.mu.Lock()
	b.last[name] = st
	b.mu.Unlock()
}

func (b *StatusBoard) All() []SourceStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]SourceStatus, 0, len(b.last))
	for _, s := range b.last {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Failing 返回最近一次失败的数据源。
func (b *StatusBoard) Failing() []SourceStatus {
	var out []SourceStatus
	for _, s := range b.All() {
		if !s.OK {
			out = append(out, s)
		}
	}
	return out
}
