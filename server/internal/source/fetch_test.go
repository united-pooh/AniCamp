package source

import (
	"os"
	"testing"
)

func TestParseMikanPage(t *testing.T) {
	raw, err := os.ReadFile("testdata/mikan_bangumi.html")
	if err != nil {
		t.Fatal(err)
	}
	items := parseMikanPage(string(raw), "https://mikanani.me")
	if len(items) < 3 {
		t.Fatalf("only %d items", len(items))
	}
	first := items[0]
	if first.Subgroup != "LoliHouse" || first.Infohash != "fe3690043c5de004ffa85101b1571c9b8c9d5a8d" {
		t.Errorf("first = %+v", first)
	}
	if first.TorrentURL != "https://mikanani.me/Download/20261215/fe3690043c5de004ffa85101b1571c9b8c9d5a8d.torrent" {
		t.Errorf("torrent = %s", first.TorrentURL)
	}
	if first.SizeBytes < 900<<20 || first.PublishedAt.IsZero() || first.Magnet == "" {
		t.Errorf("size/date/magnet = %d %v %q", first.SizeBytes, first.PublishedAt, first.Magnet)
	}
	var sawRaw bool
	for _, it := range items {
		if it.Subgroup == "生肉/不明字幕" {
			sawRaw = true
		}
	}
	if !sawRaw {
		t.Errorf("second subgroup name not parsed: %+v", items[len(items)-1])
	}
}

func TestParseMikanRSS(t *testing.T) {
	raw, err := os.ReadFile("testdata/mikan.rss")
	if err != nil {
		t.Fatal(err)
	}
	items, err := ParseRSS(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Infohash != "fe3690043c5de004ffa85101b1571c9b8c9d5a8d" || items[0].TorrentURL == "" || items[0].SizeBytes != 974231936 || items[0].PublishedAt.IsZero() {
		t.Fatalf("items = %+v", items)
	}
}

func TestParseMikanSearch(t *testing.T) {
	raw, err := os.ReadFile("testdata/mikan_search.html")
	if err != nil {
		t.Fatal(err)
	}
	hits := reMikanSearchHit.FindAllStringSubmatch(string(raw), -1)
	if len(hits) != 1 || hits[0][1] != "4119" {
		t.Fatalf("hits = %v", hits)
	}
}
