package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const defaultSearXNGBaseURL = "http://127.0.0.1:8080"

type searxngProvider struct {
	client   *http.Client
	endpoint string
}

func (p *searxngProvider) Name() string { return "searxng" }

func (p *searxngProvider) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	q := url.Values{"q": {query}, "format": {"json"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SearXNG returned HTTP %d; check the instance URL and enable JSON in its search formats", resp.StatusCode)
	}
	var payload struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes))
	if err != nil {
		return nil, fmt.Errorf("could not read SearXNG response: %w", err)
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("could not parse SearXNG response as JSON; enable JSON in its search formats: %w", err)
	}
	out := make([]SearchResult, 0, min(len(payload.Results), limit))
	for _, result := range payload.Results {
		if len(out) >= limit {
			break
		}
		if strings.TrimSpace(result.URL) == "" {
			continue
		}
		out = append(out, SearchResult{
			Title:       firstNonEmpty(strings.TrimSpace(result.Title), hostOf(result.URL)),
			URL:         strings.TrimSpace(result.URL),
			Description: strings.TrimSpace(result.Content),
			Position:    len(out) + 1,
		})
	}
	return out, nil
}

func searxngSearchURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = defaultSearXNGBaseURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("web_search: invalid SearXNG URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("web_search: SearXNG URL must be an absolute http:// or https:// URL")
	}
	if u.User != nil {
		return "", fmt.Errorf("web_search: SearXNG URL must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("web_search: SearXNG URL must not contain a query string or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, "/search") {
		u.Path += "/search"
	}
	return u.String(), nil
}
