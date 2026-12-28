package main

import (
	"context"
	"encoding/json"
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
	"scrapper/internal/torbox"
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

func TestTorBoxSeasonPackPlayback(t *testing.T) {
	var store cacheFixture
	var creates, downloads int
	upstream := fixtureTransport(func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/3/find/tt0903747":
			return 200, `{"tv_results":[{"name":"Breaking Bad"}]}`
		case "/api/v2.0/indexers/example/results/torznab":
			return 200, rss(item("Breaking.Bad.S05.1080p", cachedHash))
		case "/v1/api/torrents/checkcached":
			return 200, fmt.Sprintf(`{"success":true,"data":{%q:{"files":[
				{"id":0,"name":"S05E01.mkv"},{"id":5,"name":"S05E02.mkv"}]}}}`, cachedHash)
		case "/v1/api/torrents/createtorrent":
			creates++
			return 200, `{"success":true,"data":{"torrent_id":42}}`
		case "/v1/api/torrents/requestdl":
			downloads++
			q := r.URL.Query()
			if q.Get("torrent_id") != "42" {
				t.Error("wrong season pack")
			}
			return 200, fmt.Sprintf(`{"success":true,"data":"https://cdn.test/%s.mkv"}`, q.Get("file_id"))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			return 500, ""
		}
	})
	h, err := newHandler(testConfig(), &http.Client{Transport: upstream.withIndexers("example")}, &store, log.Default())
	if err != nil {
		t.Fatal(err)
	}
	for i, fileID := range []string{"0", "5"} {
		w := get(t, h, fmt.Sprintf("/stream/series/tt0903747:5:%d.json", i+1), 200)
		var res struct{ Streams []struct{ URL string } }
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Streams) != 1 {
			t.Fatalf("expected season pack, got %s", w.Body)
		}
		w = get(t, h, res.Streams[0].URL, 307)
		if w.Header().Get("Location") != "https://cdn.test/"+fileID+".mkv" {
			t.Fatalf("wrong file for episode %d", i+1)
		}
	}
	if creates != 1 || downloads != 2 {
		t.Fatalf("got %d adds and %d download links for two episodes", creates, downloads)
	}
}

func TestTorBoxRefreshesMissingTorrentOnce(t *testing.T) {
	var store cacheFixture
	var creates, lists, downloads int
	transport := fixtureTransport(func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/v1/api/torrents/createtorrent":
			creates++
			if creates == 1 {
				return 409, `{"success":false,"error":"DUPLICATE_ITEM"}`
			}
			return 200, `{"success":true,"data":{"torrent_id":9}}`
		case "/v1/api/torrents/mylist":
			lists++
			return 200, fmt.Sprintf(`{"success":true,"data":[{"id":7,"hash":%q}]}`, cachedHash)
		case "/v1/api/torrents/requestdl":
			downloads++
			id := r.URL.Query().Get("torrent_id")
			if id == "7" && downloads > 1 {
				return 404, `{"success":false,"error":"ITEM_NOT_FOUND"}`
			}
			if downloads == 4 {
				return 429, `{"success":false,"error":"COOLDOWN_LIMIT"}`
			}
			return 200, fmt.Sprintf(`{"success":true,"data":"https://cdn.test/%s"}`, id)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			return 500, ""
		}
	})
	opts := torbox.Options{BaseURL: "https://torbox.test/v1/api", APIKey: "private-key", Timeout: 1, Cache: &store}
	client, err := torbox.New(opts, &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	p := torbox.Playback{Hash: cachedHash, Magnet: "magnet:?xt=urn:btih:" + cachedHash, CachedOnly: true, CachedFileID: new(0)}
	for i, want := range []string{"7", "9", "", "9"} {
		link, err := client.Resolve(t.Context(), p)
		if want == "" {
			if apiErr, ok := errors.AsType[*torbox.APIError](err); !ok || apiErr.Code != "COOLDOWN_LIMIT" {
				t.Fatalf("expected rate limit without retry, got %v", err)
			}
		} else if err != nil || link != "https://cdn.test/"+want {
			t.Fatalf("play %d got %q, %v", i, link, err)
		}
	}
	if creates != 2 || lists != 1 || downloads != 5 {
		t.Fatalf("got %d adds, %d lists, %d downloads", creates, lists, downloads)
	}
	store.entries.Range(func(k, v any) bool {
		entry := v.(cacheEntry)
		if strings.Contains(k.(string), opts.APIKey) || entry.ttl != 24*time.Hour || entry.value != "9" {
			t.Error("expected a scoped, refreshed 24-hour torrent ID")
		}
		return true
	})
}
