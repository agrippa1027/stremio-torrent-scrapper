// Package filter turns Jackett search results into ranked, playable candidates.
package filter

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"scrapper/config"
	"scrapper/internal/jackett"
	"scrapper/internal/release"
)

type Kind int

const (
	KindReject Kind = iota
	KindEpisode
	KindSeasonPack
	KindSeriesPack
	KindMovie
)

type Candidate struct {
	Result jackett.Torrent
	Info   *release.Info
	Kind   Kind
	Score  int
}

var resolutions = map[string]int{"480p": 100, "720p": 200, "1080p": 300, "2160p": 400}
var sources = map[string]int{"bluray": 80, "web-dl": 70, "webrip": 55, "hdtv": 20, "dvdrip": 10}
var extraQuality = regexp.MustCompile(`(?i)\b(r5|workprint)\b`)

// Apply keeps the best copy of each release. The result limit is applied after
// cache availability is known so uncached releases cannot crowd out cached ones.
func Apply(results []jackett.Torrent, query jackett.SearchQuery, cfg config.FilterConfig) []Candidate {
	candidates, _ := ApplyWithStats(results, query, cfg)
	return candidates
}

// Stats counts rejected rows by their first failed check.
type Stats map[string]int

// ApplyWithStats keeps the valid copy with the most seeders for each hash.
// Every input row counts once, either as a candidate or as a rejection.
func ApplyWithStats(results []jackett.Torrent, query jackett.SearchQuery, cfg config.FilterConfig) ([]Candidate, Stats) {
	query.Title = release.NormalizeTitle(query.Title)
	indexByHash := make(map[string]int)
	candidates := make([]Candidate, 0, len(results))
	stats := make(Stats)

	for _, result := range results {
		result.InfoHash, result.Magnet = normalizeMagnet(result.InfoHash, result.Magnet)
		if reason := metadataRejection(result, query.Type, cfg); reason != "" {
			stats[reason]++
			continue
		}

		i, duplicate := indexByHash[result.InfoHash]
		if duplicate && result.Seeds <= candidates[i].Result.Seeds {
			stats["duplicate"]++
			continue
		}

		candidate, reason := buildCandidate(result, query, cfg)
		if reason != "" {
			stats[reason]++
			continue
		}

		if duplicate {
			// Count the displaced row and preserve its position for score ties.
			stats["duplicate"]++
			candidates[i] = candidate
		} else {
			indexByHash[result.InfoHash] = len(candidates)
			candidates = append(candidates, candidate)
		}
	}

	slices.SortStableFunc(candidates, func(a, b Candidate) int {
		return cmp.Compare(b.Score, a.Score)
	})
	return candidates, stats
}

// buildCandidate expects a normalized query title and returns the first failed check.
func buildCandidate(r jackett.Torrent, query jackett.SearchQuery, cfg config.FilterConfig) (Candidate, string) {
	info := release.Parse(r.Title)
	switch {
	case info.Error() != nil:
		return Candidate{}, "parse_error"
	case cfg.RequireTitleMatch && !release.MatchesTitle(info.Title, query.Title):
		return Candidate{}, "title_mismatch"
	case resolutions[info.Resolution] < resolutions[cfg.MinResolution]:
		return Candidate{}, "low_resolution"
	case !cfg.AllowTrashQuality && isTrashQuality(r.Title, info.Quality, cfg.TrashQualities):
		return Candidate{}, "blocked_quality"
	}

	kind, reason := classify(info, query)
	switch {
	case reason != "":
		return Candidate{}, reason
	case kind == KindSeasonPack && !cfg.AllowSeasonPacks:
		return Candidate{}, "season_pack_disabled"
	case kind == KindSeriesPack && !cfg.AllowSeriesPacks:
		return Candidate{}, "series_pack_disabled"
	}

	if reason := sizeRejection(r, info, kind, cfg); reason != "" {
		return Candidate{}, reason
	}

	candidate := Candidate{Result: r, Info: info, Kind: kind}
	candidate.Score = score(candidate)
	return candidate, ""
}

func isTrashQuality(title, quality string, blocked []string) bool {
	extra := extraQuality.FindString(title)
	return slices.ContainsFunc(blocked, func(q string) bool {
		return q != "" && (strings.EqualFold(q, quality) || strings.EqualFold(q, extra))
	})
}

func classify(info *release.Info, q jackett.SearchQuery) (Kind, string) {
	movie := q.Type == jackett.QTypeMovie
	switch {
	case movie && len(info.Seasons) == 0 && len(info.Episodes) == 0:
		return KindMovie, ""
	case movie:
		return KindReject, "series_markers"
	case release.MatchesEpisode(info, q.Season, q.Episode):
		return KindEpisode, ""
	case len(info.Seasons) == 0 && len(info.Episodes) == 0 && info.Complete:
		return KindSeriesPack, ""
	case len(info.Seasons) == 0:
		return KindReject, "missing_season"
	case !slices.Contains(info.Seasons, q.Season):
		return KindReject, "wrong_season"
	case len(info.Episodes) > 0:
		return KindReject, "wrong_episode"
	case len(info.Seasons) == 1:
		return KindSeasonPack, ""
	default:
		return KindSeriesPack, ""
	}
}

func metadataRejection(r jackett.Torrent, typ jackett.QType, cfg config.FilterConfig) string {
	switch {
	case r.InfoHash == "":
		return "invalid_hash"
	case r.Size == 0:
		return "missing_size"
	case r.Seeds < cfg.MinSeeders:
		return "low_seeders"
	}
	target := uint(2)
	if typ == jackett.QTypeSeries {
		target = 5
	}
	match := len(r.Categories) == 0
	for _, cat := range r.Categories {
		if cat/1000 == 6 && !cfg.AllowAdult {
			return "adult_category"
		}
		if cat/1000 == target {
			match = true
		}
	}
	switch {
	case !match:
		return "wrong_category"
	case release.IsArchive(r.Title):
		return "archive"
	case release.IsSampleFile(r.Title):
		return "sample"
	}
	return ""
}

func sizeRejection(r jackett.Torrent, info *release.Info, kind Kind, cfg config.FilterConfig) string {
	if kind == KindMovie {
		return ""
	}
	// An explicit episode range is more precise than the pack's file count,
	// which can also include subtitles and extras.
	var episodes int
	switch {
	case kind == KindEpisode:
		episodes = len(info.Episodes)
	case r.Files > 0:
		episodes = int(min(r.Files, 60))
	default:
		episodes = cfg.DefaultEpisodeCount * max(1, len(info.Seasons))
	}
	perEpisode := r.Size / uint64(episodes)
	switch {
	case perEpisode < cfg.MinPerEpisodeMB<<20:
		return "episode_too_small"
	case perEpisode > cfg.MaxPerEpisodeMB<<20:
		return "episode_too_large"
	}
	return ""
}

func score(c Candidate) int {
	info := c.Info
	n := resolutions[info.Resolution] + int(min(c.Result.Seeds, 100)/10)
	source := strings.ToLower(info.Quality)
	if strings.Contains(source, "remux") {
		n += 100
	} else {
		n += sources[source]
	}
	switch strings.ToLower(info.Codec) {
	case "x265", "hevc", "av1":
		n += 20
	case "x264":
		n += 10
	}
	if info.Proper || info.Repack {
		n += 10
	}
	if len(info.HDR) > 0 && info.Resolution == "2160p" {
		n += 15
	}
	switch c.Kind {
	case KindEpisode:
		n += 50
	case KindSeasonPack:
		n += 25
	}
	if c.Result.Freeleech {
		n += 5
	}
	return n
}
