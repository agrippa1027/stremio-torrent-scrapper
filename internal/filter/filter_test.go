package filter

import (
	"maps"
	"strings"
	"testing"

	"scrapper/config"
	"scrapper/internal/jackett"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var series = jackett.SearchQuery{Type: jackett.QTypeSeries, Title: "Breaking Bad", Season: 5, Episode: 16}

func testFilter() config.FilterConfig {
	return config.FilterConfig{
		MinPerEpisodeMB: 50, MaxPerEpisodeMB: 20000, DefaultEpisodeCount: 10,
		AllowSeasonPacks: true, AllowSeriesPacks: true, RequireTitleMatch: true,
		TrashQualities: []string{"cam", "telesync", "workprint"},
	}
}

func TestSeriesFiltering(t *testing.T) {
	for _, tc := range []struct {
		title  string
		sizeMB uint64
		files  uint
		want   Kind
	}{
		{"Breaking.Bad.S05E16.1080p.WEB-DL.x265", 1024, 1, KindEpisode},
		{"Breaking.Bad.S05E15", 1024, 1, KindReject},
		{"Breaking.Bad.S04E16", 1024, 1, KindReject},
		{"Breaking.Bad.S05.1080p.BluRay.x264", 8000, 16, KindSeasonPack},
		{"Breaking.Bad.Complete.Series.1080p", 32000, 0, KindSeriesPack},
		{"Breaking.Bad.S01-S05.Complete.1080p", 22000, 60, KindSeriesPack},
		{"Breaking.Bad.S01.COMPLETE.720p", 8000, 10, KindReject},
		{"Breaking.Bad.S05.COMPLETE.480p", 300, 0, KindReject},
		{"Breaking.Bad.S05.COMPLETE.720p", 600, 13, KindReject},
		{"Breaking.Bad.S05.COMPLETE.720p", 650, 13, KindSeasonPack},
		{"Breaking.Bad.S05E16.CAM", 600, 1, KindReject},
		{"Breaking.Bad.S05E16.HDTS", 600, 1, KindReject},
		{"Breaking.Bad.S05E16.1080p.workprint", 600, 1, KindReject},
		{"Better.Call.Saul.S05E16.1080p", 800, 1, KindReject},
		{"Breaking.Bad.S05E15E16", 800, 1, KindEpisode},
		{"Breaking.Bad.S05E16.720p.sample.mkv", 800, 1, KindReject},
		{"Breaking.Bad.S05E16.720p.rar", 800, 1, KindReject},
		{"Breaking.Bad.1080p", 800, 1, KindReject},
		{"Breaking.Bad.S05E16.1080p", 0, 1, KindReject},
	} {
		t.Run(tc.title, func(t *testing.T) {
			input := jackett.Torrent{Title: tc.title, Size: tc.sizeMB << 20, Files: tc.files, InfoHash: hashA}
			got := Apply([]jackett.Torrent{input}, series, testFilter())
			if tc.want == KindReject && len(got) == 0 {
				return
			}
			if len(got) != 1 || got[0].Kind != tc.want {
				t.Fatalf("got %+v, want kind %v", got, tc.want)
			}
		})
	}
}

func TestNormalizeDeduplicateAndRank(t *testing.T) {
	rows := []jackett.Torrent{
		{Title: "Breaking.Bad.S05E16.720p", Size: 1 << 30, InfoHash: hashA},
		{Title: "Breaking.Bad.S05.1080p", Size: 9 << 30, InfoHash: hashB},
		{Title: "Breaking.Bad.S05E16.720p", Size: 1 << 30, Magnet: "magnet:?xt=urn%3Abtih%3A" + strings.ToUpper(hashA), Seeds: 99},
		{Title: "Breaking.Bad.S05E16.2160p", Size: 4 << 30, Magnet: "https://indexer/secret"},
	}
	cfg := testFilter()
	got := Apply(rows, series, cfg)
	if len(got) != 2 || got[0].Result.InfoHash != hashB || got[1].Result.InfoHash != hashA || got[1].Result.Seeds != 99 {
		t.Fatalf("unexpected ranking: %+v", got)
	}
	cfg.AllowSeasonPacks = false
	cfg.MinResolution = "1080p"
	if got := Apply(rows, series, cfg); len(got) != 0 {
		t.Fatalf("disabled packs and low resolution survived: %+v", got)
	}
}

func TestExplicitEpisodeRangeSize(t *testing.T) {
	q := jackett.SearchQuery{Type: jackett.QTypeSeries, Title: "Black Clover", Season: 1, Episode: 94}
	row := jackett.Torrent{
		Title: "Black Clover (2017) [S01] [52-102] [1080p H264]", InfoHash: hashA, Size: 55091 << 20,
	}
	got, stats := ApplyWithStats([]jackett.Torrent{row}, q, testFilter())
	if len(got) != 1 || got[0].Kind != KindEpisode || len(got[0].Info.Episodes) != 51 {
		t.Fatalf("expected a 51-episode release, got %+v, rejections %v", got, stats)
	}

	// Even a single file may contain more than one episode.
	row.Files = 1
	row.Size = (51 * 50 << 20) - 1
	got, stats = ApplyWithStats([]jackett.Torrent{row}, q, testFilter())
	if len(got) != 0 || stats["episode_too_small"] != 1 {
		t.Fatalf("expected undersized range to be rejected, got %+v, rejections %v", got, stats)
	}
}

func TestStatsAccountForEachRowOnce(t *testing.T) {
	const title = "Breaking.Bad.S05E16.1080p"
	rows := []jackett.Torrent{
		{}, // Missing both hash and size.
		{InfoHash: hashA},
		{Title: title, InfoHash: hashA, Size: 1 << 30, Seeds: 1},
		{Title: title, InfoHash: hashA, Size: 1 << 30, Seeds: 2},
		{Title: title, InfoHash: hashA, Size: 1 << 30, Seeds: 1},
		{Title: "Breaking.Bad.S05E15", InfoHash: hashA, Size: 1 << 30, Seeds: 3},
		{Title: "Breaking.Bad.S04E15", InfoHash: hashB, Size: 1 << 30},
		{Title: "Breaking.Bad.1080p", InfoHash: hashB, Size: 1 << 30},
		{Title: "Other.Show.S05E15", InfoHash: hashB, Size: 1 << 30},
		{Title: title, InfoHash: hashB, Size: 25 << 30},
	}
	got, stats := ApplyWithStats(rows, series, testFilter())
	want := Stats{
		"invalid_hash": 1, "missing_size": 1, "duplicate": 2, "wrong_episode": 1,
		"wrong_season": 1, "missing_season": 1, "title_mismatch": 1, "episode_too_large": 1,
	}
	if len(got) != 1 || got[0].Result.Seeds != 2 || !maps.Equal(stats, want) {
		t.Fatalf("got %+v, rejections %v, want best valid copy and %v", got, stats, want)
	}
}

func TestNormalizeMagnet(t *testing.T) {
	canonical := "magnet:?xt=urn:btih:" + hashA
	multiple := "magnet:?xt=urn:other:1&xt=urn:btih:bad&xt=urn:btih:" + hashB + "&xt=URN:BTIH:" + strings.ToUpper(hashA)
	for _, tc := range []struct {
		hash, magnet         string
		wantHash, wantMagnet string
	}{
		{hashA, multiple, hashA, multiple},
		{"", multiple, hashB, multiple},
		{hashA, "magnet:?xt=urn:btih:" + hashB, hashA, canonical},
		{hashA, "https://indexer.test/private", hashA, canonical},
		{"", "https://indexer.test/private", "", ""},
	} {
		hash, magnet := normalizeMagnet(tc.hash, tc.magnet)
		if hash != tc.wantHash || magnet != tc.wantMagnet {
			t.Errorf("normalizeMagnet(%q, %q) = %q, %q, want %q, %q", tc.hash, tc.magnet, hash, magnet, tc.wantHash, tc.wantMagnet)
		}
	}
}

func TestMovieCategories(t *testing.T) {
	var rows []jackett.Torrent
	for i, cat := range [][]uint{{2000, 6000}, {5000}, {2040}} {
		rows = append(rows, jackett.Torrent{
			Title: "The.Matrix.1999.2160p.UHD.BluRay.REMUX.HEVC.HDR", Size: 28 << 30,
			Categories: cat, InfoHash: strings.Repeat(string(rune('a'+i)), 40),
		})
	}
	query := jackett.SearchQuery{Type: jackett.QTypeMovie, Title: "The Matrix"}
	got, stats := ApplyWithStats(rows, query, testFilter())
	if !maps.Equal(stats, Stats{"adult_category": 1, "wrong_category": 1}) {
		t.Fatalf("unexpected movie rejections: %v", stats)
	}
	if len(got) != 1 || got[0].Kind != KindMovie || got[0].Info.Resolution != "2160p" || got[0].Result.InfoHash != strings.Repeat("c", 40) {
		t.Fatalf("unexpected movie results: %+v", got)
	}
}
