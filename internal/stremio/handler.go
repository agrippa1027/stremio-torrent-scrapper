package stremio

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"scrapper/internal/jackett"
	"scrapper/internal/stream"
	"scrapper/internal/torbox"
)

var imdbID = regexp.MustCompile(`^tt[0-9]+$`)
var number = regexp.MustCompile(`^[0-9]+$`)

func parseQuery(typ, raw string) (stream.SearchQuery, bool) {
	id, ok := strings.CutSuffix(raw, ".json")
	parts := strings.Split(id, ":")
	q := stream.SearchQuery{Type: jackett.QType(typ), ID: parts[0]}
	if !ok || !imdbID.MatchString(q.ID) {
		return q, false
	}
	switch q.Type {
	case jackett.QTypeMovie:
		return q, len(parts) == 1
	case jackett.QTypeSeries:
		if len(parts) != 3 || !number.MatchString(parts[1]) || !number.MatchString(parts[2]) {
			return q, false
		}
		var err error
		q.Season, err = strconv.Atoi(parts[1])
		if err != nil {
			return q, false
		}
		q.Episode, err = strconv.Atoi(parts[2])
		return q, err == nil && q.Episode > 0
	default:
		return q, false
	}
}

func (a *Addon) streamHandler(w http.ResponseWriter, r *http.Request) {
	query, ok := parseQuery(r.PathValue("type"), r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}

	results, err := a.service.Search(r.Context(), query)
	if err != nil {
		a.logger.Error("search", "id", query.ID, "error", err)
		http.Error(w, "search failed", http.StatusBadGateway)
		return
	}

	base := requestBaseURL(r)

	resp := streamResponse{Streams: make([]videoStream, 0, len(results))}
	for _, result := range results {
		label := "TorBox [add]"
		if result.Cached {
			label = "TorBox [cached]"
		}
		if result.Resolution != "" {
			label += " " + result.Resolution
		}
		resp.Streams = append(resp.Streams, videoStream{
			Name:          label,
			Title:         result.Title,
			URL:           base + "/torbox/stream/" + a.links.add(result.Playback),
			BehaviorHints: behaviorHints{NotWebReady: true},
		})
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, resp)
}

func (a *Addon) playbackHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := a.links.get(r.PathValue("token"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	link, err := a.service.Resolve(r.Context(), p)
	switch {
	case errors.Is(err, torbox.ErrNotReady):
		w.Header().Set("Retry-After", "30")
		http.Error(w, "torrent is not ready, try again later", http.StatusServiceUnavailable)
	case errors.Is(err, torbox.ErrNoFile):
		http.Error(w, "no matching video", http.StatusNotFound)
	case err != nil:
		a.logger.Error("resolve playback", "error", err)
		http.Error(w, "playback failed", http.StatusBadGateway)
	default:
		http.Redirect(w, r, link, http.StatusTemporaryRedirect)
	}
}

func requestBaseURL(r *http.Request) string {
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(proto), "https") {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
