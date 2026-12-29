package api

import (
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func TestTaskShowsTheReplacedPoster(t *testing.T) {
	task := store.Task{WorkID: 3, CoverURL: "https://x/a.jpg"}
	if got := withLogicalName(task).CoverURL; got != "https://x/a.jpg" {
		t.Errorf("没换过海报 = %q", got)
	}
	task.CoverCustom = 7
	if got := withLogicalName(task).CoverURL; got != "/api/v1/works/3/image?kind=poster&v=7" {
		t.Errorf("换过海报 = %q", got)
	}
}
