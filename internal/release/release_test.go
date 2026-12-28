package release

import (
	"slices"
	"testing"
)

func TestResolutionIsNotEpisode(t *testing.T) {
	for name, season := range map[string]int{
		"Breaking.Bad.Season.5.1920x1080.COMPLETE": 5,
		"Some.Show.1280x720.S02.Complete":          2,
	} {
		info := Parse(name)
		if !slices.Equal(info.Seasons, []int{season}) || len(info.Episodes) != 0 {
			t.Errorf("parsed %q as seasons %v episodes %v", name, info.Seasons, info.Episodes)
		}
	}
}

func TestParseFile(t *testing.T) {
	for _, name := range []string{
		"Season 5/S05E16.mkv", "Season 05/Episode 16.mp4", "S05E15E16.avi",
		"show.5x16.m4v", "season 5 episode 16.mkv", `Season 5\05x16.webm`,
	} {
		if !MatchesEpisode(ParseFile(name), 5, 16) {
			t.Errorf("missed %q", name)
		}
	}
}

func TestMatchesTitle(t *testing.T) {
	want := NormalizeTitle("Bob’s Burgers")
	if !MatchesTitle("BOB'S.BURGERS", want) || MatchesTitle("Bob's Burgers Unlimited", want) {
		t.Fatal("title normalization does not respect title boundaries")
	}
}

func TestSampleMarkers(t *testing.T) {
	for name, sample := range map[string]bool{
		"Trailer.Park.Boys.S05E16.mkv": false,
		"Extras.S02E01.mkv":            false,
		"Season 5/Sample.mkv":          true,
		"Season 5/Extras/S05E16.mkv":   true,
		"Series.S05E16.trailer.mkv":    true,
	} {
		if IsSampleFile(name) != sample {
			t.Errorf("incorrect sample detection for %q", name)
		}
	}
}

func TestAV1Tag(t *testing.T) {
	if Parse("Show S01 [1080p][AV1]").Codec != "av1" || Parse("Show S01 [av12]").Codec != "" {
		t.Fatal("expected only a standalone AV1 tag to identify the codec")
	}
}
