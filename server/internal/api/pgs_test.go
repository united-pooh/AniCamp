package api

import (
	"net/http"
	"testing"
)

func TestPGSRejectsBadRequests(t *testing.T) {
	e := newEnv(t)
	for path, want := range map[string]int{
		"/api/v1/files/1/subtitles/e0/pgs":        http.StatusBadRequest, // 没说播到哪
		"/api/v1/files/1/subtitles/e0/pgs?at=-1":  http.StatusBadRequest,
		"/api/v1/files/1/subtitles/e0/pgs?at=NaN": http.StatusBadRequest,
		"/api/v1/files/1/subtitles/f3/pgs?at=0":   http.StatusBadRequest, // 只有内封的
		"/api/v1/files/1/subtitles/e-1/pgs?at=0":  http.StatusBadRequest,
		"/api/v1/files/1/subtitles/e0/pgs?at=0":   http.StatusNotFound,
	} {
		if resp, raw := e.do(t, "GET", path, nil, ""); resp.StatusCode != want {
			t.Errorf("%s：%d %s，应为 %d", path, resp.StatusCode, raw, want)
		}
	}
}
