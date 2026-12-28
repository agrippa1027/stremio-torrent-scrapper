package stream

import (
	"scrapper/internal/jackett"
	"scrapper/internal/torbox"
)

type SearchQuery struct {
	Type    jackett.QType
	ID      string
	Season  int
	Episode int
}

type Result struct {
	Title      string
	Resolution string
	Cached     bool
	Playback   torbox.Playback
}
