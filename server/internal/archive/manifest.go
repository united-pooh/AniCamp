package archive

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// ManifestName 是作品目录下的索引文件名（§6）。
const ManifestName = "manifest.json"

type Manifest struct {
	WorkID     int64                 `json:"work_id"`
	WorkTitle  string                `json:"work_title"`
	BgmSubject int64                 `json:"bgm_subject_id"`
	UpdatedAt  string                `json:"updated_at"`
	Entries    []store.ManifestEntry `json:"entries"`
}

// WriteManifest 把当前 DB 里的文件索引镜像到作品目录（随写随更新）。
func WriteManifest(workDir string, work *store.Work, entries []store.ManifestEntry, updatedAt string) error {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	m := Manifest{
		WorkID:     work.ID,
		WorkTitle:  work.TitleCN,
		BgmSubject: work.BgmSubjectID,
		UpdatedAt:  updatedAt,
		Entries:    entries,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(workDir, ManifestName+".tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(workDir, ManifestName))
}

// ReadManifest 读取作品目录下的索引（一致性校验 C7 用）。
func ReadManifest(workDir string) (*Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(workDir, ManifestName))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}
