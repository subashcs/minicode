package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	searchTimeout    = 15 * time.Second
	defaultResults   = 5
	maxResults       = 10
	maxSearchPageLen = 1 << 20 // bytes of the results page that are read
	searchEndpoint   = "https://html.duckduckgo.com/html/"
)

// Patterns for DuckDuckGo's HTML results page. They are read-only after init.
var (
	linkPattern    = regexp.MustCompile(`<a[^>]*class="result__a"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	snippetPattern = regexp.MustCompile(`<a[^>]*class="result__snippet"[^>]*>(.*?)</a>|<div[^>]*class="result__snippet"[^>]*>(.*?)</div>`)
	tagPattern     = regexp.MustCompile(`<[^>]+>`)
)

type webSearchInput struct {
	Query      string `json:"query"`
	MaxResults int    `json:"max_results"`
}

type searchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

func webSearchTool() Tool {
	s := webSearcher{client: &http.Client{Timeout: searchTimeout}}
	return Tool{
		Name:        "web_search",
		Description: "Search the web for current information and return the top results (title, URL, and snippet). Use this first when the user asks you to look something up; to keep the findings, follow up with edit_file.",
		Parameters: object(map[string]any{
			"query":       prop("string", "The search query to look up on the web."),
			"max_results": prop("integer", "Maximum number of results to return (default 5, max 10)."),
		}, "query"),
		Run: handler(s.search),
	}
}

// webSearcher queries DuckDuckGo's HTML endpoint, which needs no API key.
type webSearcher struct {
	client *http.Client
}

func (s webSearcher) search(ctx context.Context, in webSearchInput) (string, error) {
	if strings.TrimSpace(in.Query) == "" {
		return "", errors.New("query cannot be empty")
	}
	limit := in.MaxResults
	if limit <= 0 {
		limit = defaultResults
	}
	limit = min(limit, maxResults)

	page, err := s.fetch(ctx, in.Query)
	if err != nil {
		return "", err
	}
	results := parseResults(page, limit)
	if len(results) == 0 {
		return "No search results found.", nil
	}

	out, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// fetch downloads the results page for a query.
func (s webSearcher) fetch(ctx context.Context, query string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, searchEndpoint+"?q="+url.QueryEscape(query), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Minicode/1.0)")

	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("search request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("search returned status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchPageLen))
	if err != nil {
		return "", fmt.Errorf("read search results: %w", err)
	}
	return string(body), nil
}

// parseResults extracts up to limit results from a DuckDuckGo HTML page.
func parseResults(page string, limit int) []searchResult {
	links := linkPattern.FindAllStringSubmatch(page, limit)
	snippets := snippetPattern.FindAllStringSubmatch(page, limit)

	results := make([]searchResult, 0, len(links))
	for i, m := range links {
		r := searchResult{Title: stripHTML(m[2]), URL: html.UnescapeString(m[1])}
		if i < len(snippets) {
			// The snippet is in group 1 for <a> tags and group 2 for <div> tags.
			r.Snippet = stripHTML(snippets[i][1] + snippets[i][2])
		}
		results = append(results, r)
	}
	return results
}

// stripHTML removes tags and entities from a fragment of HTML.
func stripHTML(s string) string {
	s = tagPattern.ReplaceAllString(s, "")
	return strings.TrimSpace(html.UnescapeString(s))
}
