// Package stream coordinates title lookup, indexer search, filtering and playback.
package stream

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"charm.land/log/v2"

	"scrapper/config"
	"scrapper/internal/filter"
	"scrapper/internal/jackett"
	"scrapper/internal/tmdb"
	"scrapper/internal/torbox"
)

type StreamService struct {
	tmdb       *tmdb.Client
	jackett    *jackett.Client
	torbox     *torbox.Client
	filter     config.FilterConfig
	cachedOnly bool
}

func New(titles *tmdb.Client, indexer *jackett.Client, player *torbox.Client, cfg config.FilterConfig, cachedOnly bool) *StreamService {
	return &StreamService{tmdb: titles, jackett: indexer, torbox: player, filter: cfg, cachedOnly: cachedOnly}
}

func (s *StreamService) Search(ctx context.Context, q SearchQuery) ([]Result, error) {
	title, err := s.tmdb.TitleByIMDB(ctx, q.ID)
	if err != nil {
		return nil, fmt.Errorf("lookup title: %w", err)
	}
	if title == "" {
		log.FromContext(ctx).Debug("search skipped", "reason", "title_not_found")
		return nil, nil
	}

	query := jackett.SearchQuery{
		Type: q.Type, IMDBID: q.ID, Title: title, Season: q.Season, Episode: q.Episode,
		IncludePacks: s.filter.AllowSeasonPacks || s.filter.AllowSeriesPacks,
	}
	results, err := s.jackett.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	candidates, rejected := filter.ApplyWithStats(results, query, s.filter)
	fields := []any{"results", len(results), "candidates", len(candidates), "rejected", len(results) - len(candidates)}
	for _, reason := range slices.Sorted(maps.Keys(rejected)) {
		fields = append(fields, reason, rejected[reason])
	}
	log.FromContext(ctx).Debug("filtered Jackett results", append(fields, "duration", time.Since(start))...)

	return s.available(ctx, candidates, query)
}

func (s *StreamService) Resolve(ctx context.Context, p torbox.Playback) (string, error) {
	return s.torbox.Resolve(ctx, p)
}
