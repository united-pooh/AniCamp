package bgm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

func TestSearch(t *testing.T) {
	var got struct {
		Keyword string
		Filter  struct{ Type []int }
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v0/search/subjects" || r.URL.Query().Get("limit") != "20" {
			t.Errorf("请求不对：%s %s", r.Method, r.URL)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"total":3,"data":[
			{"id":718694,"name":"スピリットサークル","name_cn":"魂环","infobox":[{"key":"别名","value":[{"v":"Spirit Circle"}]}]},
			{"id":3758,"name":"The Soul Taker 〜魂狩〜","name_cn":"魂狩"},
			{"id":247,"name":"銀魂","name_cn":"银魂"}]}`))
	}))
	defer srv.Close()
	c := New(netx.NewHub(), netx.NewStatusBoard(), nil)
	c.BaseURL = srv.URL
	for q, want := range map[string]int{"魂环": 1, "spirit-circle": 1, "魂": 3, "魂还": 3} {
		subs, err := c.Search(context.Background(), q, 20)
		if err != nil || len(subs) != want || subs[0].ID != 718694 {
			t.Errorf("搜「%s」得到 %d 部，应为 %d：%v", q, len(subs), want, err)
		}
		if got.Keyword != q || len(got.Filter.Type) != 1 || got.Filter.Type[0] != 2 {
			t.Errorf("发出去的条件不对：%+v", got)
		}
	}
}
