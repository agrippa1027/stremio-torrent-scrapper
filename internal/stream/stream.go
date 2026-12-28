package stream

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/log/v2"

	"scrapper/internal/filter"
	"scrapper/internal/jackett"
	"scrapper/internal/release"
	"scrapper/internal/torbox"
)

// Check in rank order and stop as soon as we have enough usable results.
// No torrents are added to the account during search.
func (s *StreamService) available(ctx context.Context, candidates []filter.Candidate, q jackett.SearchQuery) ([]Result, error) {
	const batchSize = 100
	logger := log.FromContext(ctx)
	var results []Result
	var uncached, noMatch, deferred int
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
		for _, c := range batch {
			files, cached := byHash[c.Result.InfoHash]
			if !cached && s.cachedOnly {
				uncached++
				continue
			}
			result, ok := makeResult(c, q, cached, files)
			if !ok {
				noMatch++
				continue
			}
			if len(files) == 0 {
				deferred++
			}
			results = append(results, result)
			if len(results) == s.filter.MaxResults {
				break
			}
		}
		logger.Debug("TorBox cache batch checked", "checked", len(batch), "cached", len(byHash),
			"accepted", len(results)-before, "duration", time.Since(start))
		if len(results) == s.filter.MaxResults {
			break
		}
	}
	// The last cache request can include more hashes than we needed to inspect.
	skipped := len(candidates) - uncached - noMatch - len(results)
	logger.Debug("stream selection", "candidates", len(candidates), "cached_only", s.cachedOnly,
		"uncached_rejected", uncached, "no_matching_video", noMatch, "limit", s.filter.MaxResults,
		"skipped_after_limit", skipped, "streams", len(results), "file_check_deferred", deferred)
	return results, nil
}

func makeResult(c filter.Candidate, q jackett.SearchQuery, cached bool, files []torbox.TorrentFile) (Result, bool) {
	p := torbox.Playback{
		Hash:          c.Result.InfoHash,
		Magnet:        c.Result.Magnet,
		CachedOnly:    cached,
		Season:        q.Season,
		Episode:       q.Episode,
		SeriesTitle:   q.Title,
		SingleEpisode: c.Kind == filter.KindEpisode && len(c.Info.Episodes) == 1,
	}
	r := Result{
		Title: q.Title, Info: *c.Info, Kind: c.Kind, Size: c.Result.Size,
		Tracker: c.Result.Tracker, Seeds: c.Result.Seeds, Cached: cached, Playback: p,
	}
	if len(files) == 0 {
		r.cleanTags(c.Result.Title)
		return r, true
	}
	file, ok := p.SelectFile(files)
	if !ok {
		return Result{}, false
	}
	r.Playback.CachedFileID = file.ID
	if file.Size > 0 {
		r.VideoSize = uint64(file.Size)
	}

	// A pack title may omit the video specs entirely. Read them from the
	// selected file without changing the candidate's search score.
	name := file.VideoName()
	info := release.ParseFile(name)
	r.Info.Container = strings.TrimPrefix(path.Ext(name), ".")
	r.Info.Resolution = cmp.Or(info.Resolution, r.Info.Resolution)
	r.Info.Quality = cmp.Or(info.Quality, r.Info.Quality)
	r.Info.Codec = cmp.Or(info.Codec, r.Info.Codec)
	r.Info.BitDepth = cmp.Or(info.BitDepth, r.Info.BitDepth)
	r.Info.Group = cmp.Or(r.Info.Group, info.Group)
	if len(info.Audio) > 0 {
		r.Info.Audio = info.Audio
	}
	if len(info.Channels) > 0 {
		r.Info.Channels = info.Channels
	}
	if len(info.Languages) > 0 {
		r.Info.Languages = info.Languages
	}
	if len(info.HDR) > 0 {
		r.Info.HDR = info.HDR
	}
	r.Info.Subbed = r.Info.Subbed || info.Subbed
	r.Info.Dubbed = r.Info.Dubbed || info.Dubbed
	r.cleanTags(c.Result.Title + " " + path.Base(strings.ReplaceAll(name, "\\", "/")))
	return r, true
}

var (
	englishSubs = regexp.MustCompile(`(?i)\besubs?\b`)
	englishTag  = regexp.MustCompile(`(?i)\b(?:en|eng|english)\b`)
	trueWEB     = regexp.MustCompile(`(?i)\btrue[ ._-]+web\b`)
	trueHD      = regexp.MustCompile(`(?i)\btrue[ ._-]?hd\b`)
)

// Correct ambiguous go-ptt tags for display without changing search ranking.
func (r *Result) cleanTags(name string) {
	// TRUE WEB-DL describes the source, not the audio format.
	if trueWEB.MatchString(name) && !trueHD.MatchString(name) {
		r.Info.Audio = slices.DeleteFunc(slices.Clone(r.Info.Audio), func(s string) bool { return s == "TrueHD" })
	}
	// ESub can be parsed as both a release group and an English audio track.
	if englishSubs.MatchString(name) {
		r.EnglishSubs = true
		if strings.EqualFold(r.Info.Group, "esub") || strings.EqualFold(r.Info.Group, "esubs") {
			r.Info.Group = ""
		}
		if !englishTag.MatchString(name) {
			r.Info.Languages = slices.DeleteFunc(slices.Clone(r.Info.Languages), func(s string) bool { return s == "en" })
		}
	}
	if len(r.Info.Languages) > 1 {
		r.Info.Languages = languageOrder(name, r.Info.Languages)
	}
}

// The parser returns languages in rule order. Keep the order of explicit
// language tags so releases like Tam+Tel and Tel+Tam remain distinguishable.
var languageCodes = map[string]string{
	"tam": "ta", "tamil": "ta", "tel": "te", "telugu": "te", "hin": "hi", "hindi": "hi",
	"kan": "kn", "kannada": "kn", "mal": "ml", "malayalam": "ml", "eng": "en", "english": "en",
	"jpn": "ja", "japanese": "ja", "ita": "it", "italian": "it", "fra": "fr", "french": "fr",
}

func languageOrder(name string, codes []string) []string {
	ordered := make([]string, 0, len(codes))
	words := strings.FieldsFuncSeq(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) })
	for word := range words {
		code := cmp.Or(languageCodes[word], word)
		if slices.Contains(codes, code) && !slices.Contains(ordered, code) {
			ordered = append(ordered, code)
		}
	}
	for _, code := range codes {
		if !slices.Contains(ordered, code) {
			ordered = append(ordered, code)
		}
	}
	return ordered
}
