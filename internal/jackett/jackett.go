package jackett

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"charm.land/log/v2"
	jackett "github.com/webtor-io/go-jackett"
	"golang.org/x/sync/errgroup"

	"scrapper/internal/cache"
)

type Client struct {
	client  *jackett.Client
	timeout time.Duration
	redis   cache.HashStore

	mu        sync.Mutex
	indexers  []string
	refreshAt time.Time
	failures  map[string]indexerFailures
}

func New(opt Options, httpClient *http.Client) (*Client, error) {
	if strings.TrimSpace(opt.APIKey) == "" {
		return nil, errors.New("missing Jackett API key")
	}
	if strings.TrimSpace(opt.BaseURL) == "" {
		return nil, errors.New("missing Jackett base URL")
	}
	if opt.Timeout <= 0 {
		return nil, errors.New("Jackett timeout must be positive")
	}
	if httpClient == nil {
		return nil, errors.New("HTTP client is required")
	}
	// go-jackett wraps the supplied client's transport. Keep that change local.
	client := *httpClient
	client.Timeout = time.Duration(opt.Timeout) * time.Second
	j, err := jackett.New(jackett.Settings{
		ApiURL: opt.BaseURL,
		ApiKey: opt.APIKey,
		Client: &client,
	})
	if err != nil {
		return nil, err
	}
	return &Client{
		client:   j,
		timeout:  client.Timeout,
		redis:    opt.Cache,
		failures: make(map[string]indexerFailures),
	}, nil
}

func searchRequests(query SearchQuery, id string) []*jackett.FetchRequest {
	if query.Type == QTypeMovie {
		return []*jackett.FetchRequest{jackett.NewMovieSearch().WithTrackers(id).WithQuery(query.Title).Build()}
	}

	tv := jackett.NewTVSearch().WithTrackers(id).WithQuery(query.Title).WithSeason(uint(query.Season))
	requests := []*jackett.FetchRequest{tv.WithEpisode(uint(query.Episode)).Build()}
	if query.IncludePacks {
		// Some indexers exclude season packs when given an episode number.
		requests = append(requests, tv.Build())
	}
	return requests
}

func (j *Client) Search(ctx context.Context, query SearchQuery) ([]Torrent, error) {
	if query.Type != QTypeMovie && query.Type != QTypeSeries {
		return nil, fmt.Errorf("unsupported search type: %s", query.Type)
	}

	// One budget includes discovery, capability checks and both TV queries.
	// Keep the caller's context alive for TorBox when this deadline expires.
	searchCtx, cancel := context.WithTimeoutCause(ctx, j.timeout, errSearchBudget)
	defer cancel()
	ids, err := j.configuredIndexers(searchCtx)
	if err != nil {
		return nil, j.searchError(ctx, err)
	}
	log.FromContext(ctx).Debug("Jackett search started", "timeout", j.timeout, "indexers", len(ids))
	var requests []*jackett.FetchRequest
	for _, id := range ids {
		requests = append(requests, searchRequests(query, id)...)
	}

	// A failed indexer must neither cancel its siblings nor discard their results.
	// Merge in request order so equally ranked releases stay in a stable order.
	type lookup struct {
		rows    []Torrent
		started bool
		failed  bool
	}
	batches := make([]lookup, len(requests))
	var group errgroup.Group
	group.SetLimit(16)
	for i, req := range requests {
		group.Go(func() error {
			if err := searchCtx.Err(); err != nil {
				return err
			}
			batch, err := j.fetch(searchCtx, query.IMDBID, req)
			batches[i] = lookup{rows: batch, started: true, failed: err != nil}
			return err
		})
	}
	err = group.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var results []Torrent
	var seasonRows, failed, skipped int
	for i, batch := range batches {
		if !batch.started {
			skipped++
			continue
		}
		if batch.failed {
			failed++
		}
		if tv := requests[i].TV; tv != nil && tv.Episode == 0 {
			seasonRows += len(batch.rows)
		}
		results = append(results, batch.rows...)
	}
	fields := []any{"lookups", len(requests), "failed", failed, "skipped_deadline", skipped, "results", len(results)}
	if query.Type == QTypeSeries {
		fields = append(fields, "episode_results", len(results)-seasonRows, "season_results", seasonRows)
	}
	log.FromContext(ctx).Debug("Jackett results merged", fields...)
	if len(results) == 0 && err != nil {
		return nil, j.searchError(ctx, errors.Join(err, searchCtx.Err()))
	}
	return results, nil
}

// Library errors can contain entire responses and private tracker URLs.
func (j *Client) searchError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("Jackett search timed out (limit %s): %w", j.timeout, context.DeadlineExceeded)
	}
	return errors.New("Jackett search failed")
}

// Keep only the fields we use. Jackett download URLs can contain API keys.
func torrents(results []jackett.Result) []Torrent {
	out := make([]Torrent, 0, len(results))
	for _, result := range results {
		magnet := result.MagnetURI
		if magnet == "" && strings.HasPrefix(result.Link, "magnet:?") {
			magnet = result.Link
		}
		out = append(out, Torrent{
			Title:      result.Title,
			InfoHash:   result.InfoHash,
			Magnet:     magnet,
			Size:       result.Size,
			Tracker:    result.Tracker,
			Files:      result.Files,
			Seeds:      result.Seeders,
			Categories: result.Categories,
			Freeleech:  result.DownloadVolumeFactor == 0,
		})
	}
	return out
}

func (j *Client) fetch(ctx context.Context, imdbID string, req *jackett.FetchRequest) ([]Torrent, error) {
	start := time.Now()
	id := req.Trackers()[0]
	kind := "movie"
	if req.TV != nil {
		kind = "episode"
		if req.TV.Episode == 0 {
			kind = "season"
		}
	}
	key, cached := j.cachedResults(ctx, imdbID, id, req)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(cached) > 0 {
		log.FromContext(ctx).Debug("Jackett cache hit", "indexer", id, "kind", kind,
			"results", len(cached), "duration", time.Since(start))
		return cached, nil
	}
	if j.coolingDown(id) {
		log.FromContext(ctx).Debug("Jackett indexer cooling down", "indexer", id, "kind", kind)
		return nil, errors.New("indexer cooling down")
	}

	results, err := j.client.Fetch(ctx, req)
	if errors.Is(err, &jackett.UnsupportedError{}) {
		// Jackett's aggregate endpoint also falls back to a text query.
		results, err = j.client.Fetch(ctx, textSearch(req))
	}
	// A failed lookup can be masked by results from the other one.
	outcome := "ok"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		outcome = "timeout"
	case errors.Is(err, context.Canceled):
		outcome = "canceled"
	case errors.Is(err, &jackett.UnsupportedError{}):
		outcome = "unsupported"
	case err != nil:
		outcome = "failed"
	}
	log.FromContext(ctx).Debug("Jackett lookup finished", "indexer", id, "kind", kind, "outcome", outcome,
		"results", len(results), "duration", time.Since(start))
	if errors.Is(err, &jackett.UnsupportedError{}) {
		return nil, nil
	}
	// A caller disconnecting or imposing a shorter deadline says nothing
	// about the indexer's health.
	if ctx.Err() == nil || context.Cause(ctx) == errSearchBudget {
		j.recordLookup(id, err)
	}
	out := torrents(results)
	if key != "" && err == nil && len(out) > 0 && ctx.Err() == nil {
		j.cacheResults(ctx, key, id, out)
	}
	return out, err
}

func textSearch(req *jackett.FetchRequest) *jackett.FetchRequest {
	var title string
	if tv := req.TV; tv != nil {
		title = fmt.Sprintf("%s S%02d", tv.Query, tv.Season)
		if tv.Episode > 0 {
			title += fmt.Sprintf("E%02d", tv.Episode)
		}
	} else {
		title = req.Movie.Query
	}
	return jackett.NewRawSearch().WithTrackers(req.Trackers()...).WithQuery(title).Build()
}
