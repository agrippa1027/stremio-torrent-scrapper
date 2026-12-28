package stremio

import (
	"testing"

	"scrapper/internal/filter"
	"scrapper/internal/release"
	"scrapper/internal/stream"
	"scrapper/internal/torbox"
)

func TestEpisodeStreamText(t *testing.T) {
	r := stream.Result{
		Title: "Black Clover", Cached: true, Kind: filter.KindSeasonPack,
		Info: release.Info{
			Resolution: "1080p", Codec: "av1", Quality: "BluRay", Container: "mkv",
			Audio: []string{"OPUS"}, Channels: []string{"2.0"}, Languages: []string{"dual audio"},
			Group: "BlackRabbit",
		},
		VideoSize: 295 << 20, Size: 49 << 30, Tracker: "52BT", Seeds: 1,
		Playback: torbox.Playback{Season: 1, Episode: 94},
	}
	const url = "https://addon.test/torbox/stream/opaque"
	v := formatStream(r, url)
	want := "Black Clover S01E94 — BlackRabbit\nMKV · Opus 2.0 · Dual audio\nTorBox cached · 52BT · 1 seed"
	if v.Name != "1080p Blu-ray · AV1 · 295 MiB" || v.Description != want ||
		v.URL != url || !v.BehaviorHints.NotWebReady || v.BehaviorHints.VideoSize != r.VideoSize {
		t.Fatalf("unexpected stream metadata: %+v", v)
	}

	r.Info = release.Info{Group: "bad\nline"}
	r.Tracker = "https://private/key"
	r.VideoSize = 0
	v = formatStream(r, url)
	if v.Name != "TorBox" || v.Description != "Black Clover S01E94\nSeason pack · 49.0 GiB\nTorBox cached · 1 seed" ||
		v.BehaviorHints.VideoSize != 0 {
		t.Fatalf("invalid fallback or pack size shown as file size: %+v", v)
	}
}

func TestMovieStreamText(t *testing.T) {
	r := stream.Result{
		Title: "Scene", Cached: true, Kind: filter.KindMovie,
		Info: release.Info{
			Year: "2026", Resolution: "2160p", Quality: "WEB-DL", Codec: "h265", HDR: []string{"SDR"},
			Audio: []string{"DDP", "AAC"}, Channels: []string{"5.1"},
			Languages: []string{"hi", "te", "ta", "ml", "kn"},
		},
		Size: 20 << 30, Tracker: "TheRARBG", Seeds: 243, EnglishSubs: true,
	}
	v := formatStream(r, "https://addon.test/torbox/stream/opaque")
	want := "Scene (2026) · SDR · DD+ 5.1 / AAC\nHindi, Telugu, Tamil, Malayalam, Kannada · EN subs\nTorBox cached · TheRARBG · 243 seeds"
	if v.Name != "4K WEB-DL · HEVC · 20.0 GiB" || v.Description != want {
		t.Fatalf("unexpected movie text: %+v", v)
	}
}
