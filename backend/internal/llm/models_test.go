package llm

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 云端模型列表取不到时(Key 不对、服务不支持、地址没填或不通)返回空列表而不是报错,页面上直接填写模型名
func TestListModelsWhenUnavailable(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		status   int
		body     string
		want     []string
	}{
		{"openai 正常返回", ProviderOpenAI, http.StatusOK, `{"data":[{"id":"m-a"},{"id":"m-b"}]}`, []string{"m-a", "m-b"}},
		{"openai Key 不对", ProviderOpenAI, http.StatusUnauthorized, `{"error":"bad key"}`, nil},
		{"openai 列表为空", ProviderOpenAI, http.StatusOK, `{"data":[]}`, nil},
		{"anthropic 正常返回", ProviderAnthropic, http.StatusOK, `{"data":[{"id":"m-c"}]}`, []string{"m-c"}},
		{"anthropic 服务报错", ProviderAnthropic, http.StatusServiceUnavailable, `busy`, nil},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		}))
		got, err := New(c.provider, srv.URL, "k").ListModels()
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		names := make([]string, 0, len(got))
		for _, m := range got {
			names = append(names, m.Name)
		}
		if strings.Join(names, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: models = %v, want %v", c.name, names, c.want)
		}
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, p := range []string{ProviderOpenAI, ProviderAnthropic} {
		for _, base := range []string{"", closed.URL} {
			got, err := New(p, base, "").ListModels()
			if err != nil || len(got) != 0 {
				t.Errorf("%s 地址 %q: models = %v, err = %v; want empty, nil", p, base, got, err)
			}
		}
	}
}
