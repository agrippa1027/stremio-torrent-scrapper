package stream

import (
	"context"
	"fmt"
	"slices"
	"time"

	"charm.land/log/v2"

	"scrapper/internal/filter"
	"scrapper/internal/torbox"
)

// Check in rank order and stop as soon as we have enough usable results.
// No torrents are added to the account during search.
func (s *StreamService) available(ctx context.Context, candidates []filter.Candidate, q SearchQuery) ([]Result, error) {
	const batchSize = 100
	var results []Result
	for batch := range slices.Chunk(candidates, batchSize) {
		hashes := make([]string, len(batch))
		for i, c := range batch {
			hashes[i] = c.Result.InfoHash
		}

		start := time.Now()
		byHash, err := s.torbox.CheckCached(ctx, hashes, q.Episode > 0)
		if err != nil {
			return nil, fmt.Errorf("check cache: %w", err)
		}

		before := len(results)
		var full bool
		results, full = s.appendAvailable(results, batch, byHash, q)
		log.FromContext(ctx).Debug("TorBox cache batch checked", "checked", len(batch), "cached", len(byHash),
			"cached_only", s.cachedOnly, "accepted", len(results)-before, "limit_reached", full, "duration", time.Since(start))
		if full {
			break
		}
	}
	return results, nil
}

func (s *StreamService) appendAvailable(
	results []Result,
	batch []filter.Candidate,
	byHash map[string][]torbox.TorrentFile,
	q SearchQuery,
) ([]Result, bool) {
	for _, c := range batch {
		files, cached := byHash[c.Result.InfoHash]
		if !cached && s.cachedOnly {
			continue
		}

		p := torbox.Playback{
			Hash:          c.Result.InfoHash,
			Magnet:        c.Result.Magnet,
			CachedOnly:    cached,
			Season:        q.Season,
			Episode:       q.Episode,
			SingleEpisode: c.Kind == filter.KindEpisode && len(c.Info.Episodes) == 1,
		}
		// With no file list, defer selection until playback.
		_, matches := p.SelectFile(files)
		if len(files) > 0 && !matches {
			continue
		}

		results = append(results, Result{
			Title: c.Result.Title, Resolution: c.Info.Resolution, Cached: cached, Playback: p,
		})
		if len(results) == s.filter.MaxResults {
			return results, true
		}
	}
	return results, false
}
