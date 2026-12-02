package server

import "testing"

func TestWebSearchOptsSearXNG(t *testing.T) {
	m := &Manager{webSearchOn: true, webSearchBackend: "searxng"}
	opts := m.WebSearchOpts()
	if !opts.Enabled {
		t.Fatal("SearXNG should not require an API key")
	}
	if opts.Backend != "searxng" {
		t.Fatalf("backend = %q, want searxng", opts.Backend)
	}
	if opts.SearXNGBaseURL != defaultSearXNGURL {
		t.Fatalf("SearXNG URL = %q, want %q", opts.SearXNGBaseURL, defaultSearXNGURL)
	}

	custom := "https://search.example/searxng"
	m.searxngURL = custom
	if got := m.WebSearchOpts().SearXNGBaseURL; got != custom {
		t.Fatalf("custom SearXNG URL = %q, want %q", got, custom)
	}
}
