package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charm.land/log/v2"

	"scrapper/config"
)

const (
	cachedHash    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	uncachedHash  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	wrongPackHash = "cccccccccccccccccccccccccccccccccccccccc"
)

// All requests use an in-process transport, including Jackett's parallel lookups.
type fixtureTransport func(*http.Request) (int, string)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r)
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

func (f fixtureTransport) withIndexers(ids ...string) fixtureTransport {
	body := "<indexers>"
	for _, id := range ids {
		body += fmt.Sprintf(`<indexer id="%s" configured="true"/>`, id)
	}
	return func(r *http.Request) (int, string) {
		if r.URL.Host == "jackett.test" {
			switch r.URL.Query().Get("t") {
			case "indexers":
				return 200, body + "</indexers>"
			case "caps":
				return 200, `<caps><searching><movie-search available="yes" supportedParams="q"/>
					<tv-search available="yes" supportedParams="q,season,ep"/></searching></caps>`
			}
		}
		return f(r)
	}
}

func testConfig() config.Config {
	return config.Config{
		TMDB:    config.TMDBOptions{APIKey: "tmdb-key", BaseURL: "https://tmdb.test/3", TimeoutSeconds: 1},
		Jackett: config.JackettConfig{APIKey: "jackett-key", BaseURL: "https://jackett.test", Timeout: 1},
		Torbox:  config.TorboxConfig{APIKey: "torbox-key", BaseURL: "https://torbox.test/v1/api", Timeout: 1, CachedOnly: true},
		Filter: config.FilterConfig{
			MaxResults: 1, MinPerEpisodeMB: 50, MaxPerEpisodeMB: 20000,
			DefaultEpisodeCount: 10, AllowSeasonPacks: true, RequireTitleMatch: true,
		},
	}
}

func testHandler(t *testing.T, cfg config.Config, upstream fixtureTransport) http.Handler {
	t.Helper()
	handler, err := newHandler(cfg, &http.Client{Transport: upstream.withIndexers("example")}, nil, log.Default())
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestClientConfigurationRequired(t *testing.T) {
	cfg := testConfig()
	if _, err := newHandler(cfg, &http.Client{}, nil, nil); err == nil || !strings.Contains(err.Error(), "logger") {
		t.Fatalf("expected missing logger error, got %v", err)
	}
	for _, tc := range []struct {
		name    string
		timeout *int
	}{
		{"Jackett", &cfg.Jackett.Timeout},
		{"TMDB", &cfg.TMDB.TimeoutSeconds},
		{"TorBox", &cfg.Torbox.Timeout},
	} {
		before := *tc.timeout
		*tc.timeout = 0
		_, err := newHandler(cfg, &http.Client{}, nil, log.Default())
		*tc.timeout = before
		if err == nil || !strings.Contains(err.Error(), tc.name+" timeout") {
			t.Errorf("expected missing %s timeout error, got %v", tc.name, err)
		}
	}
}

func get(t *testing.T, h http.Handler, url string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", url, nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("GET %s: got %d %s, want %d", url, w.Code, w.Body, status)
	}
	return w
}

func item(title, hash string) string {
	return fmt.Sprintf(`<item><title>%s</title><size>8589934592</size><torznab:attr name="infohash" value="%s"/></item>`, title, hash)
}

func rss(items string) string {
	return `<rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>` + items + "</channel></rss>"
}

func TestDebugLogs(t *testing.T) {
	upstream := fixtureTransport(func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/3/find/tt0903747":
			return 200, `{"tv_results":[{"name":"Breaking Bad"}]}`
		case "/api/v2.0/indexers/example/results/torznab":
			if r.URL.Query().Get("ep") == "" {
				// A malformed pack response includes private data in the library error.
				return 502, "private-tracker-response"
			}
			return 200, rss(item("Breaking.Bad.S05E16.1080p", cachedHash) +
				item("Breaking.Bad.S05E15", strings.Repeat("d", 40)) +
				item("private-release", "") +
				item("Breaking.Bad.S05E16.2160p", uncachedHash) +
				item("Breaking.Bad.S05.2160p", wrongPackHash) +
				item("Breaking.Bad.S05E16.720p", strings.Repeat("e", 40)))
		case "/v1/api/torrents/checkcached":
			return 200, fmt.Sprintf(`{"success":true,"data":{%q:{},%q:{"files":[{"name":"private-S05E01.mkv"}]}}}`, cachedHash, wrongPackHash)
		default:
			t.Errorf("unexpected request %s", r.URL)
			return 500, ""
		}
	})
	var logs strings.Builder
	logger := log.New(&logs)
	logger.SetFormatter(log.LogfmtFormatter)
	h, err := newHandler(testConfig(), &http.Client{Transport: upstream.withIndexers("example")}, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	const url = "/stream/series/tt0903747:5:16.json"
	logger.SetLevel(log.InfoLevel)
	get(t, h, url, 200)
	if logs.Len() != 0 {
		t.Fatalf("unexpected logs at info level: %s", logs.String())
	}

	logger.SetLevel(log.DebugLevel)
	get(t, h, url, 200)
	get(t, h, "/torbox/stream/private-token", 404)
	for _, want := range []string{"id=tt0903747", "kind=episode outcome=ok", "kind=season outcome=failed",
		"lookups=2 failed=1 skipped_deadline=0", "episode_results=6 season_results=0",
		"results=6 candidates=4 rejected=2 invalid_hash=1 wrong_episode=1",
		"checked=4 cached=2 accepted=1", "uncached_rejected=1 no_matching_video=1",
		"limit=1 skipped_after_limit=1 streams=1 file_check_deferred=1",
		"duration=", "playback link missing or expired"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing %q in logs: %s", want, logs.String())
		}
	}
	for _, secret := range []string{"-key", "private-", "://", "magnet:", cachedHash} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("debug logs exposed %q", secret)
		}
	}
}

func TestSeriesSearchAndPlayback(t *testing.T) {
	for _, tc := range []struct {
		name, files, fileID string
		wantLookups         int
	}{
		{"cached ID", `[{"id":3,"name":"S05E01.mp4"},{"id":35,"name":"Season 5/S05E16.mkv"}]`, "35", 0},
		{"cached ID zero", `[{"id":0,"name":"Season 5/S05E16.mkv"}]`, "0", 0},
		{"missing ID", `[{"name":"Season 5/S05E16.mkv"}]`, "12", 2},
		{"missing file list", `null`, "12", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSeriesSearchAndPlayback(t, tc.files, tc.fileID, tc.wantLookups)
		})
	}
}

func testSeriesSearchAndPlayback(t *testing.T, files, fileID string, wantLookups int) {
	cfg := testConfig()
	creates, checks, lookups := 0, 0, 0
	h := testHandler(t, cfg, func(r *http.Request) (int, string) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/3/find/tt0903747":
			return 200, `{"tv_results":[{"name":"Breaking Bad"}]}`
		case "/api/v2.0/indexers/example/results/torznab":
			if q.Get("t") != "tvsearch" || q.Get("season") != "5" || q.Get("q") != "Breaking Bad" || q.Get("apikey") != "jackett-key" {
				t.Errorf("Jackett query: %v", q)
			}
			if q.Get("ep") == "16" {
				return 200, rss(item("Breaking.Bad.S05E16.2160p", uncachedHash) + item("Wrong.Show.S05E16.1080p", cachedHash))
			}
			return 200, rss(item("Breaking.Bad.S05.1080p", cachedHash) + item("Breaking.Bad.S05.2160p", wrongPackHash))
		case "/v1/api/torrents/checkcached":
			checks++
			if q.Get("list_files") != "true" || q.Get("hash") != uncachedHash+","+wrongPackHash+","+cachedHash || r.Header.Get("Authorization") != "Bearer torbox-key" {
				t.Errorf("unexpected cache request: %v", q)
			}
			return 200, `{"success":true,"data":[
				{"hash":"` + strings.ToUpper(cachedHash) + `","files":` + files + `},
				{"hash":"` + wrongPackHash + `","files":[{"name":"Season 5/S05E01.mkv"}]}]}`
		case "/v1/api/torrents/createtorrent":
			creates++
			if r.Method != "POST" || r.FormValue("magnet") != "magnet:?xt=urn:btih:"+cachedHash || r.FormValue("add_only_if_cached") != "true" {
				t.Errorf("bad create request: %v", r.Form)
			}
			if creates > 1 {
				return 400, `{"success":false,"error":"DUPLICATE_ITEM"}`
			}
			return 200, `{"success":true,"data":{"torrent_id":7}}`
		case "/v1/api/torrents/mylist":
			return 200, `{"success":true,"data":[{"id":7,"hash":"` + cachedHash + `"}]}`
		case "/v1/api/torrents/myitem":
			lookups++
			if q.Get("id") != "7" {
				t.Errorf("wrong torrent: %v", q)
			}
			return 200, `{"success":true,"data":{"id":7,"download_present":true,"files":[
				{"id":1,"name":"S05E01.mp4","size":4000},
				{"id":12,"name":"Season 5/S05E16.mkv","size":2000}]}}`
		case "/v1/api/torrents/requestdl":
			if q.Get("token") != "torbox-key" || q.Get("file_id") != fileID || q.Get("torrent_id") != "7" || q.Get("redirect") != "false" {
				t.Errorf("wrong file: %v", q)
			}
			return 200, `{"success":true,"data":"https://cdn.test/episode.mkv"}`
		default:
			t.Errorf("unexpected request %s", r.URL)
			return 500, ""
		}
	})
	w := get(t, h, "http://addon.test/stream/series/tt0903747:05:16.json", 200)
	if creates != 0 || checks != 1 {
		t.Fatalf("search made %d create and %d cache calls", creates, checks)
	}
	for _, unwanted := range []string{"-key", "magnet:", cachedHash, "infoHash", "thumbnail", "badges", "/labels/"} {
		if strings.Contains(w.Body.String(), unwanted) {
			t.Fatalf("unexpected %s in stream response", unwanted)
		}
	}
	var res struct {
		Streams []struct{ URL, Name, Description string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Streams) != 1 {
		t.Fatalf("unexpected results %s, %v", w.Body, err)
	}
	s := res.Streams[0]
	if !strings.HasPrefix(s.URL, "https://addon.test/torbox/stream/") || s.Name != "1080p" ||
		!strings.HasPrefix(s.Description, "Breaking Bad S05E16") ||
		!strings.Contains(s.Description, "Season pack · 8.0 GiB\nTorBox cached") {
		t.Fatalf("bad stream: %+v", s)
	}
	// Replay must also work when TorBox reports an existing torrent.
	for range 2 {
		w = get(t, h, s.URL+"?cached=0&episode=1&file_id=99", 307)
		if w.Header().Get("Location") != "https://cdn.test/episode.mkv" {
			t.Fatalf("unexpected redirect: %v", w.Header())
		}
	}
	if lookups != wantLookups {
		t.Fatalf("got %d myitem calls, want %d", lookups, wantLookups)
	}
}

func TestSearchStopsWhenCacheBatchesFillLimit(t *testing.T) {
	cfg := testConfig()
	cfg.Filter.MaxResults = 2
	var movies strings.Builder
	for i := range 201 {
		movies.WriteString(item("The.Matrix.1999.1080p", fmt.Sprintf("%040x", i+1)))
	}

	checks := 0
	h := testHandler(t, cfg, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/3/find/tt0133093":
			return 200, `{"movie_results":[{"title":"The Matrix"}]}`
		case "/api/v2.0/indexers/example/results/torznab":
			return 200, rss(movies.String())
		case "/v1/api/torrents/checkcached":
			checks++
		default:
			t.Errorf("unexpected request %s", r.URL)
			return 500, ""
		}

		hashes := strings.Split(r.URL.Query().Get("hash"), ",")
		if len(hashes) != 100 {
			t.Errorf("cache request %d has %d hashes", checks, len(hashes))
			return 500, ""
		}
		// One match in the first batch, two in the second. No file lists.
		if checks == 1 {
			return 200, fmt.Sprintf(`{"success":true,"data":{%q:{}}}`, hashes[99])
		}
		return 200, fmt.Sprintf(`{"success":true,"data":{%q:{},%q:{}}}`, hashes[0], hashes[1])
	})

	w := get(t, h, "http://addon.test/stream/movie/tt0133093.json", 200)
	var res struct{ Streams []json.RawMessage }
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Streams) != 2 || checks != 2 {
		t.Fatalf("got %d streams from %d cache requests, want 2 of each", len(res.Streams), checks)
	}
}

func TestUncachedMovie(t *testing.T) {
	cfg := testConfig()
	cfg.Torbox.CachedOnly = false
	h := testHandler(t, cfg, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/3/find/tt0133093":
			return 200, `{"movie_results":[{"title":"The Matrix"}]}`
		case "/api/v2.0/indexers/example/results/torznab":
			if r.URL.Query().Get("t") != "movie" {
				t.Error("expected movie search")
			}
			return 200, rss(item("The.Matrix.1999.1080p", uncachedHash))
		case "/v1/api/torrents/checkcached":
			return 200, `{"success":true,"data":[]}`
		case "/v1/api/torrents/createtorrent":
			if r.FormValue("add_only_if_cached") != "" {
				t.Error("uncached add blocked")
			}
			return 200, `{"success":true,"data":{"torrent_id":2}}`
		case "/v1/api/torrents/myitem":
			return 200, `{"success":true,"data":{"id":2,"download_present":false}}`
		default:
			t.Errorf("unexpected request %s", r.URL)
			return 500, ""
		}
	})
	w := get(t, h, "http://addon.test/stream/movie/tt0133093.json", 200)
	var res struct {
		Streams []struct{ URL, Name, Description string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Streams) != 1 ||
		res.Streams[0].Name != "1080p · 8.0 GiB" || res.Streams[0].Description != "The Matrix (1999)\nAdd to TorBox · 0 seeds" {
		t.Fatalf("unexpected movie results: %s, %v", w.Body, err)
	}
	get(t, h, res.Streams[0].URL, 503)
}
