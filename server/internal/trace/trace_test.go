package trace_test

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

func TestDisabledDoesNothing(t *testing.T) {
	ctx := context.Background()
	got, s := trace.Start(ctx, "不该记")
	s.Set("k", 1)
	s.Finish()
	if s != nil || got != ctx {
		t.Fatal("没开启时应该什么都不做")
	}
}

func TestQueriesHangUnderTheRunningStep(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trace.jsonl")
	stop, err := trace.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, outer := trace.Start(context.Background(), "外层")
	_, inner := trace.Start(ctx, "内层")
	if _, err := st.CountWorks(); err != nil {
		t.Fatal(err)
	}
	inner.Finish()
	if err := st.SetSetting("a", "b"); err != nil {
		t.Fatal(err)
	}
	outer.Finish()
	st.Close()
	stop()

	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	parent := map[string]string{}
	for sc := bufio.NewScanner(f); sc.Scan(); {
		var s trace.Span
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		if s.Trace == outer.Trace {
			parent[s.Name] = s.Parent
		}
	}
	want := map[string]string{"外层": "", "内层": outer.ID, "db CountWorks": inner.ID, "db SetSetting": outer.ID}
	for name, id := range want {
		if got, ok := parent[name]; !ok || got != id {
			t.Errorf("%s 的父步骤是 %q（有记录 %v），应为 %q", name, got, ok, id)
		}
	}
}
