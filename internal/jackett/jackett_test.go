package jackett

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type timeoutTransport struct{}

func (timeoutTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("request to %s: %w", r.URL, context.DeadlineExceeded)
}

type jackettTransport func(*http.Request) (string, error)

func (f jackettTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := f(r)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

const (
	discovery = "/api/v2.0/indexers/all/results/torznab"
	fastPath  = "/api/v2.0/indexers/fast/results/torznab"
	slowPath  = "/api/v2.0/indexers/slow/results/torznab"
	both      = `<indexers><indexer id="fast" configured="true"/><indexer id="slow" configured="true"/></indexers>`
	caps      = `<caps><searching><movie-search available="yes" supportedParams="q"/>
		<tv-search available="yes" supportedParams="q,season,ep"/></searching></caps>`
)

func newTestClient(t *testing.T, f jackettTransport) *Client {
	t.Helper()
	c, err := New(Options{BaseURL: "https://jackett.test", APIKey: "private-key", Timeout: 8}, &http.Client{Transport: f})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func release(title string) string {
	return "<rss><channel><item><title>" + title + "</title></item></channel></rss>"
}

func TestSearchKeepsFastResultsAndRetriesAfterCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var discoveries, attempts atomic.Int32
		client := newTestClient(t, func(r *http.Request) (string, error) {
			q := r.URL.Query()
			if q.Get("apikey") != "private-key" {
				t.Error("missing API key")
			}
			if r.URL.Path == discovery {
				if q.Get("t") != "indexers" || q.Get("configured") != "true" {
					t.Error("aggregate endpoint used for a search")
				}
				discoveries.Add(1)
				time.Sleep(2 * time.Second)
				return both, nil
			}
			if q.Get("t") == "caps" {
				return caps, nil
			}
			switch r.URL.Path {
			case slowPath:
				if attempts.Add(1) <= 2 {
					<-r.Context().Done()
					return "", r.Context().Err()
				}
				return release("recovered"), nil
			case fastPath:
				time.Sleep(time.Second)
				return release("fast"), nil
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
				return "", errors.New("unexpected path")
			}
		})
		query := SearchQuery{Type: QTypeMovie, Title: "Test"}
		for i, seconds := range []int{8, 8, 1} {
			start := time.Now()
			results, err := client.Search(t.Context(), query)
			if err != nil || len(results) != 1 || results[0].Title != "fast" {
				t.Fatalf("search %d lost fast results: %v, %v", i, results, err)
			}
			if elapsed := time.Since(start); elapsed != time.Duration(seconds)*time.Second {
				t.Fatalf("search %d took %s, want %ds", i, elapsed, seconds)
			}
		}
		if discoveries.Load() != 1 || attempts.Load() != 2 {
			t.Fatalf("got %d discoveries, %d slow requests", discoveries.Load(), attempts.Load())
		}
		time.Sleep(cooldown)
		results, err := client.Search(t.Context(), query)
		if err != nil || len(results) != 2 || results[0].Title != "fast" || results[1].Title != "recovered" {
			t.Fatalf("expected both sources in stable order after cooldown, got %v, %v", results, err)
		}
		if discoveries.Load() != 2 {
			t.Fatal("indexer list was not refreshed")
		}
	})
}

func TestSeriesSearchIsolatesFailuresAndFallsBackToText(t *testing.T) {
	client := newTestClient(t, func(r *http.Request) (string, error) {
		q := r.URL.Query()
		switch r.URL.Path {
		case discovery:
			return both, nil
		case fastPath:
			if q.Get("t") == "caps" {
				return caps, nil
			}
			if q.Get("ep") == "" {
				return "", errors.New("private upstream failure")
			}
			return release("episode"), nil
		case slowPath:
			if q.Get("t") == "caps" {
				return `<caps><searching><search available="yes" supportedParams="q"/></searching></caps>`, nil
			}
			if q.Get("t") != "search" {
				t.Error("expected a text search on a text-only indexer")
			}
			return release(q.Get("q")), nil
		}
		return "", errors.New("unexpected path")
	})
	results, err := client.Search(t.Context(), SearchQuery{Type: QTypeSeries, Title: "Test", Season: 1, Episode: 2, IncludePacks: true})
	if err != nil || len(results) != 3 || results[0].Title != "episode" || results[1].Title != "Test S01E02" || results[2].Title != "Test S01" {
		t.Fatalf("unexpected results: %v, %v", results, err)
	}
}

func TestCallerDeadlineDoesNotDisableIndexers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := newTestClient(t, func(r *http.Request) (string, error) {
			switch r.URL.Query().Get("t") {
			case "indexers":
				return both, nil
			case "caps":
				return caps, nil
			}
			select {
			case <-r.Context().Done():
				return "", r.Context().Err()
			case <-time.After(2 * time.Second):
				return release("result"), nil
			}
		})
		query := SearchQuery{Type: QTypeMovie, Title: "Test"}
		for range failureLimit {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			_, err := client.Search(ctx, query)
			cancel()
			if err != context.DeadlineExceeded {
				t.Fatalf("expected caller deadline, got %v", err)
			}
		}
		if results, err := client.Search(t.Context(), query); err != nil || len(results) != 2 {
			t.Fatalf("caller deadlines disabled an indexer: %v, %v", results, err)
		}
	})
}

func TestSearchTimeoutRedactsRequest(t *testing.T) {
	opts := Options{BaseURL: "https://jackett.test", APIKey: "private-key", Timeout: 17}
	client, err := New(opts, &http.Client{Transport: timeoutTransport{}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Search(t.Context(), SearchQuery{Type: QTypeSeries, Title: "Example", Season: 1, Episode: 2, IncludePacks: true})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "17s") {
		t.Fatalf("expected Jackett timeout with configured limit, got %v", err)
	}
	if strings.Contains(err.Error(), opts.APIKey) || strings.Contains(err.Error(), opts.BaseURL) {
		t.Fatal("timeout error exposed the request URL or API key")
	}
}
