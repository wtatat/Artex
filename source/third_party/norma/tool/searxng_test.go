package tool

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearXNGConfig(t *testing.T) {
	if _, err := NewWebSearch(WebSearchConfig{Backend: "searxng"}); err != nil {
		t.Fatalf("searxng should use the local default URL: %v", err)
	}
	for _, raw := range []string{"example.com", "ftp://example.com", "http://user:pass@example.com", "http://example.com/?format=json"} {
		if _, err := NewWebSearch(WebSearchConfig{Backend: "searxng", SearXNGBaseURL: raw}); err == nil {
			t.Errorf("invalid SearXNG URL %q should error", raw)
		}
	}
}

func TestSearXNGSearchURL(t *testing.T) {
	for input, want := range map[string]string{
		"":                               "http://127.0.0.1:8080/search",
		"https://search.example":         "https://search.example/search",
		"https://search.example/":        "https://search.example/search",
		"https://search.example/searxng": "https://search.example/searxng/search",
		"https://search.example/search/": "https://search.example/search",
	} {
		got, err := searxngSearchURL(input)
		if err != nil {
			t.Errorf("searxngSearchURL(%q): %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("searxngSearchURL(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSearXNGSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("path = %q, want /search", r.URL.Path)
		}
		if r.URL.Query().Get("q") != "test query" || r.URL.Query().Get("format") != "json" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[
			{"title":"First","url":"https://a.example/1","content":"First snippet"},
			{"title":"","url":"https://b.example/2","content":"Second snippet"},
			{"title":"Third","url":"https://c.example/3","content":"Third snippet"}
		]}`))
	}))
	defer srv.Close()

	results, err := WebSearchProbe(context.Background(), WebSearchConfig{Backend: "searxng", SearXNGBaseURL: srv.URL}, "test query", 2)
	if err != nil {
		t.Fatalf("WebSearchProbe: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(results), results)
	}
	if results[0].Title != "First" || results[0].Description != "First snippet" || results[0].Position != 1 {
		t.Errorf("bad first result: %+v", results[0])
	}
	if results[1].Title != "b.example" || results[1].Position != 2 {
		t.Errorf("empty title should use the host and positions should be contiguous: %+v", results[1])
	}
}

func TestSearXNGHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	provider := &searxngProvider{client: srv.Client(), endpoint: srv.URL + "/search"}
	if _, err := provider.Search(context.Background(), "test", 3); err == nil {
		t.Fatal("expected an HTTP error")
	}
}
