package source

import (
	"crypto/sha1"
	"encoding/hex"
	"testing"
)

func TestParseTorrentMultiFile(t *testing.T) {
	info := "d5:filesld6:lengthi100e4:pathl6:01.mkveed6:lengthi50e4:pathl3:CDs6:a.flaceee4:name4:Showe"
	raw := []byte("d8:announce3:url4:info" + info + "e")
	ti, err := ParseTorrent(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum([]byte(info))
	if ti.Infohash != hex.EncodeToString(sum[:]) {
		t.Errorf("infohash = %s", ti.Infohash)
	}
	if ti.Name != "Show" || len(ti.Files) != 2 || ti.Files[0] != "Show/01.mkv" || ti.Files[1] != "Show/CDs/a.flac" || ti.Size != 150 {
		t.Errorf("got %+v", ti)
	}
}

func TestParseTorrentSingleFile(t *testing.T) {
	ti, err := ParseTorrent([]byte("d4:infod6:lengthi42e4:name5:a.mkvee"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ti.Files) != 1 || ti.Files[0] != "a.mkv" || ti.Size != 42 {
		t.Errorf("got %+v", ti)
	}
}
