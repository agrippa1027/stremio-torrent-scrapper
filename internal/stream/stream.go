package stream

import (
	"context"
	"fmt"
	"slices"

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
		available, err := s.torbox.CheckCached(ctx, hashes, q.Episode > 0)
		if err != nil {
			return nil, fmt.Errorf("check cache: %w", err)
		}
		for _, c := range batch {
			files, cached := available[c.Result.InfoHash]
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
			if len(files) > 0 {
				if _, ok := p.SelectFile(files); !ok {
					continue
				}
			}
			results = append(results, Result{
				Title: c.Result.Title, Resolution: c.Info.Resolution, Cached: cached, Playback: p,
			})
			if len(results) == s.filter.MaxResults {
				return results, nil
			}
		}
	}
	return results, nil
}
