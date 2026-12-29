package archive

import (
	"path/filepath"
	"testing"
)

func TestRelAndAbs(t *testing.T) {
	for _, c := range []struct{ root, full, rel string }{
		{"/a/番剧", "/a/番剧/甲/01.mkv", "甲/01.mkv"},
		{"/a/番剧/", "/a/番剧/甲/01.mkv", "甲/01.mkv"},
		{"/a/番剧", "/a/番剧2/甲/01.mkv", "/a/番剧2/甲/01.mkv"}, // 名字开头一样，但不在里面
		{"/a/番剧", "/b/01.mkv", "/b/01.mkv"},
		{"/a/番剧", "/a/番剧/../外面.mkv", "/a/外面.mkv"},
		{"", "/b/01.mkv", "/b/01.mkv"},
	} {
		got := Rel(c.root, c.full)
		if got != c.rel {
			t.Errorf("Rel(%q, %q) = %q，want %q", c.root, c.full, got, c.rel)
		}
		if back := Abs(c.root, got); back != filepath.Clean(c.full) {
			t.Errorf("Abs(%q, %q) = %q，want %q", c.root, got, back, filepath.Clean(c.full))
		}
	}
	if !Within("/a/番剧", "/a/番剧/甲") || Within("/a/番剧", "/a/番剧2/甲") || Within("/a/番剧", Abs("/a/番剧", "../外面.mkv")) {
		t.Error("Within 判断有误")
	}
}
