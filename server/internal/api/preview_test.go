package api

import (
	"net/http"
	"testing"
)

func TestPreviewRejectsBadRequests(t *testing.T) {
	e := newEnv(t)
	for path, want := range map[string]int{
		"/api/v1/files/1/previews/-1": http.StatusBadRequest,
		"/api/v1/files/1/previews/x":  http.StatusBadRequest,
		"/api/v1/files/1/previews/0":  http.StatusNotFound,
	} {
		if resp, raw := e.do(t, "GET", path, nil, ""); resp.StatusCode != want {
			t.Errorf("%s：%d %s，应为 %d", path, resp.StatusCode, raw, want)
		}
	}
}
