package stream

import (
	"scrapper/internal/filter"
	"scrapper/internal/jackett"
	"scrapper/internal/release"
	"scrapper/internal/torbox"
)

type SearchQuery struct {
	Type    jackett.QType
	ID      string
	Season  int
	Episode int
}

type Result struct {
	Title       string
	Info        release.Info
	Kind        filter.Kind
	Tracker     string
	Seeds       uint
	Size        uint64
	VideoSize   uint64
	EnglishSubs bool
	Cached      bool
	Playback    torbox.Playback
}
