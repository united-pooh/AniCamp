package library

import (
	"crypto/sha1"
	"encoding/hex"
	"io"
	"os"
	"strings"
)

const (
	edgeBytes  = 64 << 10
	sumVersion = "ends:" // 以前存的是整个文件的校验值，靠前缀区分
)

// Fingerprint 返回文件大小和校验值。只读开头和结尾各 64 KB：几 GB 的视频在 NAS 上也一下就好，
// 配上大小，足够认出「还是那个文件，只是换了地方」。
func Fingerprint(path string) (size int64, sum string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, "", err
	}
	size = info.Size()
	h := sha1.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, edgeBytes)); err != nil {
		return size, "", err
	}
	if tail := max(size-edgeBytes, edgeBytes); tail < size {
		if _, err := io.Copy(h, io.NewSectionReader(f, tail, edgeBytes)); err != nil {
			return size, "", err
		}
	}
	return size, sumVersion + hex.EncodeToString(h.Sum(nil)), nil
}

func hasFingerprint(sum string) bool { return strings.HasPrefix(sum, sumVersion) }
