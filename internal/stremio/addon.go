// Package stremio serves the HTTP API consumed by Stremio.
package stremio

import (
	"context"
	"net/http"

	"charm.land/log/v2"

	"scrapper/config"
	"scrapper/internal/stream"
	"scrapper/internal/torbox"
)

type Service interface {
	Search(context.Context, stream.SearchQuery) ([]stream.Result, error)
	Resolve(context.Context, torbox.Playback) (string, error)
}

type Addon struct {
	manifest config.ManifestConfig
	service  Service
	logger   *log.Logger
	links    playbackLinks
}

func New(manifest config.ManifestConfig, service Service, logger *log.Logger) *Addon {
	return &Addon{manifest: manifest, service: service, logger: logger}
}

func (a *Addon) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /manifest.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, a.manifest)
	})
	mux.HandleFunc("GET /stream/{type}/{id}", a.streamHandler)
	mux.HandleFunc("GET /torbox/stream/{token}", a.playbackHandler)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
