package media

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// 用户自己上传的剧照 / 海报 / 背景图。放在数据目录的 custom/ 下而不是 cache/：缓存可以随时清空，这些是用户的数据。

const MaxCustomImage = 12 << 20

var (
	ErrNotImage      = errors.New("不是图片（支持 JPG / PNG / WebP / GIF）")
	ErrImageTooLarge = errors.New("图片超过 12MB")
)

var customExt = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif"}

func validKind(kind string) bool { return kind == "still" || kind == "poster" || kind == "banner" }

func (m *Service) customGlob(kind string, id int64) string {
	return filepath.Join(m.CustomDir, kind+"-"+strconv.FormatInt(id, 10)+".*")
}

// SaveCustomImage 校验并保存一张自定义图，返回版本号（上传时的 unix 毫秒，拼进图片地址里让浏览器换图）。
// 同一张图换了格式时，旧文件会被清掉；校验失败时原来那张不动。
func (m *Service) SaveCustomImage(kind string, id int64, r io.Reader) (int64, error) {
	if !validKind(kind) {
		return 0, fmt.Errorf("未知的图片种类：%s", kind)
	}
	if m.CustomDir == "" {
		return 0, errors.New("没有配置自定义图片目录")
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxCustomImage+1))
	if err != nil {
		return 0, err
	}
	if len(data) > MaxCustomImage {
		return 0, ErrImageTooLarge
	}
	ext, ok := customExt[http.DetectContentType(data)]
	if !ok {
		return 0, ErrNotImage
	}
	if err := os.MkdirAll(m.CustomDir, 0o755); err != nil {
		return 0, err
	}
	name := kind + "-" + strconv.FormatInt(id, 10) + ext
	dst := filepath.Join(m.CustomDir, name)
	tmp := filepath.Join(m.CustomDir, "."+name+".tmp") // 以点开头：不会被 still-5.* 这类匹配扫到而误删
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return 0, err
	}
	if err := m.RemoveCustomImage(kind, id); err != nil { // 旧格式的文件
		os.Remove(tmp)
		return 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return 0, err
	}
	return time.Now().UnixMilli(), nil
}

// CustomImagePath 返回自定义图的路径。
func (m *Service) CustomImagePath(kind string, id int64) (string, bool) {
	if m.CustomDir == "" || !validKind(kind) {
		return "", false
	}
	files, _ := filepath.Glob(m.customGlob(kind, id))
	for _, f := range files {
		if filepath.Ext(f) != ".tmp" {
			return f, true
		}
	}
	return "", false
}

// RemoveCustomImage 删掉自定义图（没有也不算错）。
func (m *Service) RemoveCustomImage(kind string, id int64) error {
	if m.CustomDir == "" || !validKind(kind) {
		return nil
	}
	files, _ := filepath.Glob(m.customGlob(kind, id))
	for _, f := range files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// PurgeEpisodeCovers 清掉某一集缓存的剧照和截帧，下次有人看时重新取 / 重新截。
func (m *Service) PurgeEpisodeCovers(episodeID int64) {
	files, _ := filepath.Glob(filepath.Join(m.cacheDir, "covers", strconv.FormatInt(episodeID, 10)+"-*"))
	for _, f := range files {
		_ = os.Remove(f)
	}
}

// PurgeImage 清掉图片中转缓存里某个地址的那份，连同缩小的。
func (m *Service) PurgeImage(raw string) {
	if raw == "" {
		return
	}
	_ = os.Remove(m.imageCachePath(raw))
	_ = os.Remove(m.imageCachePath(m.cardImage(raw)))
	_ = os.Remove(m.thumbPath(raw))
	m.thumbBad.Delete(raw)
}
