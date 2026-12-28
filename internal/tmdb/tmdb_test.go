package tmdb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"charm.land/log/v2"
	"github.com/redis/go-redis/v9"
)

type fakeCache struct {
	title  string
	err    error
	writes int
}

func (c *fakeCache) Get(ctx context.Context, key string) *redis.StringCmd {
	return redis.NewStringResult(c.title, c.err)
}

func (c *fakeCache) Set(ctx context.Context, key string, value any, ttl time.Duration) *redis.StatusCmd {
	c.writes++
	c.title = value.(string)
	return redis.NewStatusResult("OK", nil)
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTitleCache(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cache    fakeCache
		response string
		want     string
		requests int
		writes   int
	}{
		{"hit", fakeCache{title: "Cached"}, "", "Cached", 0, 0},
		{"miss", fakeCache{err: redis.Nil}, `{"tv_results":[{"name":"Show"}]}`, "Show", 1, 1},
		{"unavailable", fakeCache{err: errors.New("offline")}, `{"movie_results":[{"title":"Movie"}]}`, "Movie", 1, 1},
		{"no results", fakeCache{err: redis.Nil}, `{}`, "", 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			httpClient := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/3/find/tt123" || r.URL.Query().Get("external_source") != "imdb_id" || r.Header.Get("Authorization") != "Bearer token" {
					t.Errorf("bad request: %s, %v", r.URL, r.Header)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.response))}, nil
			})}
			c, err := New(Options{BaseURL: "https://tmdb.test/3", APIKey: "token", TimeoutSeconds: 1}, httpClient, &tc.cache, log.Default())
			if err != nil {
				t.Fatal(err)
			}
			title, err := c.TitleByIMDB(t.Context(), " tt123 ")
			if err != nil || title != tc.want || calls != tc.requests || tc.cache.writes != tc.writes {
				t.Fatalf("title=%q err=%v requests=%d writes=%d", title, err, calls, tc.cache.writes)
			}
		})
	}
}
