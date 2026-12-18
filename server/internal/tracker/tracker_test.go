package tracker

import (
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func TestInAutoRange(t *testing.T) {
	cases := []struct {
		from, to, ep float64
		want         bool
	}{
		{0, 0, 7, true},
		{5, 0, 4, false},
		{5, 0, 5, true},
		{0, 12, 13, false},
		{3, 6, 6, true},
		{3, 6, 2, false},
	}
	for _, c := range cases {
		w := &store.Work{AutoEpFrom: c.from, AutoEpTo: c.to}
		if got := InAutoRange(w, c.ep); got != c.want {
			t.Errorf("range [%v,%v] ep %v = %v, want %v", c.from, c.to, c.ep, got, c.want)
		}
	}
}

func TestPickReleasePrefers1080pSimplified(t *testing.T) {
	got := PickRelease([]store.Release{
		{ID: 1, Resolution: "720p", Lang: "zh-Hans"},
		{ID: 2, Resolution: "1080p", Lang: "zh-Hant"},
		{ID: 3, Resolution: "1080p", Lang: "zh-Hans+zh-Hant"},
	})
	if got.ID != 3 {
		t.Fatalf("picked %d, want 3", got.ID)
	}
}
