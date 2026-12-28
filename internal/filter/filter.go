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
	title := release.NormalizeTitle(query.Title)
	seen := make(map[string]int)
	candidates := make([]Candidate, 0, len(results))

	for _, r := range results {
		r.InfoHash, r.Magnet = normalizeMagnet(r.InfoHash, r.Magnet)
		if r.InfoHash == "" ||
			r.Size == 0 ||
			r.Seeds < cfg.MinSeeders ||
			!validCategory(r.Categories, query.Type, cfg.AllowAdult) ||
			release.IsArchive(r.Title) ||
			release.IsSampleFile(r.Title) {
			continue
		}

		i, duplicate := seen[r.InfoHash]
		if duplicate && candidates[i].Result.Seeds >= r.Seeds {
			continue
		}

		info := release.Parse(r.Title)
		if info.Error() != nil ||
			(cfg.RequireTitleMatch && !release.MatchesTitle(info.Title, title)) ||
			resolutions[info.Resolution] < resolutions[cfg.MinResolution] {
			continue
		}

		if !cfg.AllowTrashQuality && isTrashQuality(r.Title, info.Quality, cfg.TrashQualities) {
			continue
		}

		kind := classify(info, query)
		if kind == KindReject ||
			(kind == KindSeasonPack && !cfg.AllowSeasonPacks) ||
			(kind == KindSeriesPack && !cfg.AllowSeriesPacks) {
			continue
		}

		if !validSize(r, info, kind, cfg) {
			continue
		}

		c := Candidate{Result: r, Info: info, Kind: kind}
		c.Score = score(c)
		if duplicate {
			candidates[i] = c
			continue
		}
		seen[r.InfoHash] = len(candidates)
		candidates = append(candidates, c)
	}

	slices.SortStableFunc(candidates, func(a, b Candidate) int { return cmp.Compare(b.Score, a.Score) })
	return candidates
}

func isTrashQuality(title, quality string, blocked []string) bool {
	extra := extraQuality.FindString(title)
	return slices.ContainsFunc(blocked, func(q string) bool {
		return q != "" && (strings.EqualFold(q, quality) || strings.EqualFold(q, extra))
	})
}

func classify(info *release.Info, q jackett.SearchQuery) Kind {
	movie := q.Type == jackett.QTypeMovie
	switch {
	case movie && len(info.Seasons) == 0 && len(info.Episodes) == 0:
		return KindMovie
	case movie:
		return KindReject
	case release.MatchesEpisode(info, q.Season, q.Episode):
		return KindEpisode
	case len(info.Episodes) > 0:
		return KindReject
	case len(info.Seasons) == 0 && info.Complete:
		return KindSeriesPack
	case !slices.Contains(info.Seasons, q.Season):
		return KindReject
	case len(info.Seasons) == 1:
		return KindSeasonPack
	default:
		return KindSeriesPack
	}
}

func validCategory(categories []uint, typ jackett.QType, allowAdult bool) bool {
	target := uint(2)
	if typ == jackett.QTypeSeries {
		target = 5
	}
	match := len(categories) == 0
	for _, cat := range categories {
		if cat/1000 == 6 && !allowAdult {
			return false
		}
		if cat/1000 == target {
			match = true
		}
	}
	return match
}

func validSize(r jackett.Torrent, info *release.Info, kind Kind, cfg config.FilterConfig) bool {
	if kind == KindMovie {
		return true
	}
	// File counts cover the entire pack, including multi-season releases.
	pack := kind == KindSeasonPack || kind == KindSeriesPack
	episodes := 1
	switch {
	case pack && r.Files > 0:
		episodes = int(min(r.Files, 60))
	case pack:
		episodes = cfg.DefaultEpisodeCount * max(1, len(info.Seasons))
	}
	perEpisode := r.Size / uint64(episodes)
	return perEpisode >= cfg.MinPerEpisodeMB<<20 && perEpisode <= cfg.MaxPerEpisodeMB<<20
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
