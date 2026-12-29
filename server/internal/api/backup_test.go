package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestBackupListAndDownload(t *testing.T) {
	e := newEnv(t)
	resp, raw := e.do(t, "POST", "/api/v1/backup", nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("备份 %d %s", resp.StatusCode, raw)
	}
	resp, raw = e.do(t, "GET", "/api/v1/backups", nil, "")
	var got struct {
		Backups []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"backups"`
		Dir string `json:"dir"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Backups) != 1 || got.Backups[0].Size == 0 || got.Dir == "" {
		t.Fatalf("列表 %d %s", resp.StatusCode, raw)
	}
	resp, raw = e.do(t, "GET", "/api/v1/backups/"+got.Backups[0].Name, nil, "")
	if resp.StatusCode != http.StatusOK || int64(len(raw)) != got.Backups[0].Size || string(raw[:2]) != "PK" {
		t.Fatalf("下载 %d，%d 字节", resp.StatusCode, len(raw))
	}
	if resp, _ = e.do(t, "GET", "/api/v1/backups/anicamp.db", nil, ""); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("不是备份的文件：%d，want 400", resp.StatusCode)
	}

	// 备份里有密钥，不是管理员的账号看不到
	if _, err := e.st.DB().Exec(`UPDATE users SET is_admin = 0`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/backups", "/api/v1/backups/" + got.Backups[0].Name} {
		if resp, _ = e.do(t, "GET", path, nil, ""); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s 非管理员得到 %d，want 403", path, resp.StatusCode)
		}
	}
}
