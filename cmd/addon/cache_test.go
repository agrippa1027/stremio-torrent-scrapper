package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/log/v2"
	"github.com/redis/go-redis/v9"

	"scrapper/internal/jackett"
)

type cacheFixture struct {
	entries sync.Map
	err     error
}

type cacheEntry struct {
	value string
	ttl   time.Duration
}

type hashField struct {
	key, indexer string
}

func (c *cacheFixture) Get(_ context.Context, key string) *redis.StringCmd {
	return c.load(key)
}

func (c *cacheFixture) HGet(_ context.Context, key, field string) *redis.StringCmd {
	return c.load(hashField{key, field})
}

func (c *cacheFixture) load(key any) *redis.StringCmd {
	if c.err != nil {
		return redis.NewStringResult("", c.err)
	}
	if v, ok := c.entries.Load(key); ok {
		return redis.NewStringResult(v.(cacheEntry).value, nil)
	}
	return redis.NewStringResult("", redis.Nil)
}

func (c *cacheFixture) Set(_ context.Context, key string, value any, ttl time.Duration) *redis.StatusCmd {
	if c.err == nil {
		c.entries.Store(key, cacheEntry{value.(string), ttl})
	}
	return redis.NewStatusResult("OK", c.err)
}

func (c *cacheFixture) HSetEXWithArgs(_ context.Context, key string, opts *redis.HSetEXOptions, args ...string) *redis.IntCmd {
	if c.err != nil {
		return redis.NewIntResult(0, c.err)
	}
	if len(args) != 2 || opts.ExpirationType != redis.HSetEXExpirationEX {
		return redis.NewIntResult(0, errors.New("expected one hash field with expiration in seconds"))
	}
	c.entries.Store(hashField{key, args[0]}, cacheEntry{args[1], time.Duration(opts.ExpirationVal) * time.Second})
	return redis.NewIntResult(1, nil)
}

func TestJackettCacheReusesSeasonAndRechecksTorBox(t *testing.T) {
	var store cacheFixture
	var episodes, seasons atomic.Int32
	checks := 0
	upstream := fixtureTransport(func(r *http.Request) (int, string) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/3/find/tt0903747":
			return 200, `{"tv_results":[{"name":"Breaking Bad"}]}`
		case "/api/v2.0/indexers/example/results/torznab":
			if q.Get("ep") == "" {
				seasons.Add(1)
				return 200, rss(item("Breaking.Bad.S05.1080p", cachedHash))
			}
			episodes.Add(1)
			return 200, rss(item("Breaking.Bad.S05E"+q.Get("ep")+".1080p", uncachedHash))
		case "/v1/api/torrents/checkcached":
			checks++
			if q.Get("hash") != uncachedHash+","+cachedHash {
				t.Errorf("expected episode and pack, got %q", q.Get("hash"))
			}
			if checks == 2 {
				return 200, `{"success":true,"data":[]}`
			}
			return 200, fmt.Sprintf(`{"success":true,"data":{%q:{}}}`, cachedHash)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			return 500, ""
		}
	})
	h, err := newHandler(testConfig(), &http.Client{Transport: upstream.withIndexers("example")}, &store, log.Default())
	if err != nil {
		t.Fatal(err)
	}
	for i, suffix := range []string{"05:16", "5:16", "5:17"} {
		w := get(t, h, "/stream/series/tt0903747:"+suffix+".json", 200)
		if strings.Contains(w.Body.String(), "Breaking.Bad.S05.1080p") != (i != 1) {
			t.Fatalf("search %d returned stale availability: %s", i+1, w.Body)
		}
	}
	if episodes.Load() != 2 || seasons.Load() != 1 || checks != 3 {
		t.Fatalf("got %d episode, %d season, %d TorBox calls", episodes.Load(), seasons.Load(), checks)
	}
	for _, key := range []string{"jackett:tt0903747:5", "jackett:tt0903747:5:16", "jackett:tt0903747:5:17"} {
		if v, ok := store.entries.Load(hashField{key, "example"}); !ok || v.(cacheEntry).ttl != 30*time.Minute {
			t.Errorf("expected a 30-minute entry for %s", key)
		}
	}
}

func TestJackettMovieCache(t *testing.T) {
	var store cacheFixture
	calls := 0
	upstream := fixtureTransport(func(r *http.Request) (int, string) {
		calls++
		switch calls {
		case 1:
			return 502, "failed lookup"
		case 2:
			return 200, rss("")
		}
		release := item("The.Matrix.1999.1080p", cachedHash)
		return 200, rss(strings.Replace(release, "</item>", "<link>https://jackett.test/download?apikey=private-key</link></item>", 1))
	})
	opts := jackett.Options{BaseURL: "https://jackett.test", APIKey: "private-key", Timeout: 1, Cache: &store}
	client, err := jackett.New(opts, &http.Client{Transport: upstream.withIndexers("example")})
	if err != nil {
		t.Fatal(err)
	}
	search := func() ([]jackett.Torrent, error) {
		return client.Search(t.Context(), jackett.SearchQuery{Type: jackett.QTypeMovie, IMDBID: "tt0133093", Title: "The Matrix"})
	}
	if _, err := search(); err == nil {
		t.Fatal("expected failed lookup")
	}
	if results, err := search(); err != nil || len(results) != 0 {
		t.Fatalf("expected empty lookup, got %v, %v", results, err)
	}
	check := func(wantCalls int) {
		t.Helper()
		results, err := search()
		if err != nil || len(results) != 1 || results[0].InfoHash != cachedHash || calls != wantCalls {
			t.Fatalf("got %v, %v after %d calls, want a movie after %d calls", results, err, calls, wantCalls)
		}
	}
	check(3)
	check(3)
	field := hashField{"jackett:tt0133093", "example"}
	v, ok := store.entries.Load(field)
	if !ok {
		t.Fatal("expected movie under its IMDb key")
	}
	entry := v.(cacheEntry)
	if entry.ttl != 30*time.Minute || strings.Contains(entry.value, opts.APIKey) {
		t.Error("incorrect TTL or exposed Jackett API key")
	}
	store.entries.Store(field, cacheEntry{value: "corrupt"})
	check(4) // Refresh a corrupt entry.
	check(4)
	store.err = errors.New("Redis offline")
	check(5) // Neither read nor write failures should fail the search.
}

func TestJackettCacheSeparatesIndexersAndKeepsHitsDuringCooldown(t *testing.T) {
	var first, second atomic.Int32
	upstream := fixtureTransport(func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/api/v2.0/indexers/first/results/torznab":
			first.Add(1)
			return 200, rss(item("First", cachedHash))
		case "/api/v2.0/indexers/second/results/torznab":
			call := second.Add(1)
			if call != 2 {
				return 502, "upstream failure"
			}
			return 200, rss(item("Second", uncachedHash))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			return 500, ""
		}
	})
	opts := jackett.Options{BaseURL: "https://jackett.test", APIKey: "private-key", Timeout: 1, Cache: &cacheFixture{}}
	client, err := jackett.New(opts, &http.Client{Transport: upstream.withIndexers("first", "second")})
	if err != nil {
		t.Fatal(err)
	}
	search := func(imdbID string, want int) {
		t.Helper()
		results, err := client.Search(t.Context(), jackett.SearchQuery{Type: jackett.QTypeMovie, IMDBID: imdbID, Title: "Same title"})
		if err != nil || len(results) != want || results[0].InfoHash != cachedHash || (want == 2 && results[1].InfoHash != uncachedHash) {
			t.Fatalf("search %s: got %v, %v", imdbID, results, err)
		}
	}
	search("tt001", 1)
	search("tt001", 2) // Retry just the failed source.
	search("tt002", 1)
	search("tt003", 1)
	search("tt004", 1) // Second source is cooling down.
	search("tt001", 2) // Both cached results are still available.
	if first.Load() != 4 || second.Load() != 4 {
		t.Fatalf("expected four live calls per source, got %d and %d", first.Load(), second.Load())
	}
}
