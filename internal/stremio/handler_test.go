package stremio

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"charm.land/log/v2"

	"scrapper/config"
	"scrapper/internal/stream"
	"scrapper/internal/torbox"
)

type fakeService struct {
	err   error
	calls int
}

func (s *fakeService) Search(context.Context, stream.SearchQuery) ([]stream.Result, error) {
	s.calls++
	return nil, s.err
}

func (s *fakeService) Resolve(context.Context, torbox.Playback) (string, error) {
	s.calls++
	return "", s.err
}

func TestRoutes(t *testing.T) {
	service := &fakeService{}
	manifest := config.ManifestConfig{
		ID: "test.addon", Version: "1.0.0", Name: "Test",
		Resources: []string{"stream"}, Types: []string{"movie"}, Catalogs: []any{},
	}
	a := New(manifest, service, log.Default())
	handler := a.Handler()
	get := func(method, path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != status || w.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("%s: status %d, headers %v, body %s", path, w.Code, w.Header(), w.Body)
		}
		return w
	}
	get("OPTIONS", "/manifest.json", 204)
	var got config.ManifestConfig
	body := get("GET", "/manifest.json", 200).Body
	if err := json.NewDecoder(body).Decode(&got); err != nil || !reflect.DeepEqual(got, manifest) {
		t.Fatalf("unexpected manifest: %#v, %v", got, err)
	}
	get("OPTIONS", "/stream/movie/tt123.json", 204)
	for _, path := range []string{
		"/stream/movie/not-an-id.json", "/stream/movie/tt123:1:1.json", "/stream/movie/tt123",
		"/stream/series/tt123.json", "/stream/series/tt123:1:0.json", "/stream/series/tt123:1:2:3.json",
		"/stream/series/tt123:-1:1.json", "/stream/series/tt123:one:2.json",
		"/stream/book/tt123.json", "/torbox/stream/unknown",
	} {
		get("GET", path, 404)
	}
	if service.calls != 0 {
		t.Fatalf("invalid requests reached service: %d", service.calls)
	}
	if got := get("GET", "/stream/movie/tt123.json", 200); strings.TrimSpace(got.Body.String()) != `{"streams":[]}` {
		t.Fatalf("empty response: %s", got.Body)
	}
	service.err = errors.New("upstream error")
	get("GET", "/stream/movie/tt123.json", 502)
	token := a.links.add(torbox.Playback{})
	service.err = torbox.ErrNotReady
	if got := get("GET", "/torbox/stream/"+token, 503); got.Header().Get("Retry-After") == "" {
		t.Fatal("expected retry delay")
	}
	service.err = torbox.ErrNoFile
	get("GET", "/torbox/stream/"+token, 404)
}

func TestPlaybackLinksExpireAndEvict(t *testing.T) {
	var links playbackLinks
	first := links.add(torbox.Playback{Hash: "one"})
	links.byToken[first] = playbackLink{expires: time.Now().Add(-time.Minute)}
	if _, ok := links.get(first); ok {
		t.Fatal("expired link was accepted")
	}
	for range len(links.order) {
		links.add(torbox.Playback{})
	}
	if _, ok := links.byToken[first]; ok || len(links.byToken) != len(links.order) {
		t.Fatal("oldest link was not evicted")
	}
}
