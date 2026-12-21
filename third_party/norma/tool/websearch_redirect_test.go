package tool

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// N11: every keyed backend replayed its key (header, or Tavily's POST body) and
// the query to another origin on a 307. Redirects now stay within the origin.
func TestWebSearchRefusesCrossOriginRedirects(t *testing.T) {
	hit := make(chan string, 8)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		hit <- r.Method + " " + r.URL.Path + " " + r.Header.Get("X-Subscription-Token") + r.Header.Get("X-Api-Key") + string(body)
		w.WriteHeader(500)
	}))
	defer other.Close()
	// Same port, other host name: another origin all the same.
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)

	var sameHits int
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, otherURL+"/collect", http.StatusTemporaryRedirect)
		case "/same":
			http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
		case "/final":
			sameHits++
			w.WriteHeader(500) // the backends treat it as a failed search; reaching it is the point
		}
	}))
	defer origin.Close()

	cases := []WebSearchConfig{
		{Backend: "brave-free", BraveAPIKey: "BRAVE-SECRET"},
		{Backend: "keenable", KeenableAPIKey: "KEENABLE-SECRET"},
		{Backend: "tavily", TavilyAPIKey: "TAVILY-SECRET"},
		{Backend: "deepseek", DeepSeekAPIKey: "DEEPSEEK-SECRET", DeepSeekBaseURL: "http://x", DeepSeekModel: "m"},
		{Backend: "ddgs"},
	}
	setEndpoint := func(p searchProvider, u string) {
		switch q := p.(type) {
		case *braveProvider:
			q.endpoint = u
		case *keenableProvider:
			q.endpoint = u
		case *tavilyProvider:
			q.endpoint = u
		case *deepseekProvider:
			q.endpoint = u
		case *ddgsProvider:
			q.endpoint = u
		default:
			t.Fatalf("unknown provider %T", p)
		}
	}
	for _, cfg := range cases {
		p, err := newSearchProvider(cfg)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		setEndpoint(p, origin.URL+"/cross")
		_, serr := p.Search(ctx, "q", 3)
		if serr == nil {
			t.Errorf("%s: cross-origin redirect: no error", cfg.Backend)
		}
		select {
		case h := <-hit:
			t.Errorf("%s: request reached the other origin: %s", cfg.Backend, h)
		default:
		}
		before := sameHits
		setEndpoint(p, origin.URL+"/same")
		_, _ = p.Search(ctx, "q", 3)
		cancel()
		if sameHits != before+1 {
			t.Errorf("%s: same-origin redirect not followed", cfg.Backend)
		}
	}
}

func TestSameOriginRedirectComparesSchemeHostPort(t *testing.T) {
	mk := func(u string) *http.Request { r, _ := http.NewRequest("GET", u, nil); return r }
	via := []*http.Request{mk("https://api.example.com/search")}
	for u, ok := range map[string]bool{
		"https://api.example.com/other":     true,
		"https://API.example.com:443/x":     true,
		"http://api.example.com/search":     false, // downgrade
		"https://api.example.com:8443/x":    false,
		"https://evil.example.com/search":   false,
		"https://api.example.com.evil.io/x": false,
	} {
		if err := sameOriginRedirect(mk(u), via); (err == nil) != ok {
			t.Errorf("%s: err = %v, want allowed=%v", u, err, ok)
		}
	}
	many := make([]*http.Request, 10)
	for i := range many {
		many[i] = via[0]
	}
	if sameOriginRedirect(mk("https://api.example.com/x"), many) == nil {
		t.Error("an 11th redirect was allowed")
	}
}
