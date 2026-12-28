package stream

import (
	"slices"
	"testing"

	"scrapper/internal/filter"
	"scrapper/internal/jackett"
	"scrapper/internal/release"
)

func TestMovieDisplayTags(t *testing.T) {
	for _, tc := range []struct {
		name             string
		audio, languages []string
		group            string
		subs             bool
	}{
		{"Scene (2026) TRUE WEB-DL - 4K SDR - HEVC - [Tel + Tam + Hin + Mal + Kan] - (DD+5.1 - 640Kbps & AAC) - 20GB - ESub",
			[]string{"DDP", "AAC"}, []string{"te", "ta", "hi", "ml", "kn"}, "", true},
		{"Scene.2026.4K.WEB-DL.Tam+Tel+Hin+Kan+Mal DDP5.1.H.265",
			[]string{"DDP"}, []string{"ta", "te", "hi", "kn", "ml"}, "", false},
		{"Scene (2026) 1080p BluRay TrueHD ENG-GROUP",
			[]string{"TrueHD"}, []string{"en"}, "GROUP", false},
	} {
		c := filter.Candidate{Result: jackett.Torrent{Title: tc.name}, Info: release.Parse(tc.name), Kind: filter.KindMovie}
		r, ok := makeResult(c, jackett.SearchQuery{Title: "Scene"}, true, nil)
		if !ok || !slices.Equal(r.Info.Audio, tc.audio) || !slices.Equal(r.Info.Languages, tc.languages) ||
			r.Info.Group != tc.group || r.EnglishSubs != tc.subs {
			t.Errorf("%q: got audio %v, languages %v, group %q, English subtitles %t", tc.name, r.Info.Audio, r.Info.Languages, r.Info.Group, r.EnglishSubs)
		}
	}
}
