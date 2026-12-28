package stremio

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"scrapper/internal/filter"
	"scrapper/internal/release"
	"scrapper/internal/stream"
)

// Stremio renders Name in bold and preserves line breaks in Description.
func formatStream(r stream.Result, url string) videoStream {
	info := r.Info
	res := info.Resolution
	if res == "2160p" {
		res = "4K"
	}
	source := strings.ReplaceAll(info.Quality, "BluRay", "Blu-ray")
	quality := strings.TrimSpace(res + " " + source)

	size := sizeText(r.VideoSize)
	pack := ""
	if size == "" {
		// Never advertise an entire pack's size as the selected file size.
		switch {
		case r.Kind == filter.KindSeasonPack:
			pack = "Season pack"
		case r.Kind == filter.KindSeriesPack:
			pack = "Series pack"
		case len(info.Episodes) > 1:
			pack = fmt.Sprintf("%d episodes", len(info.Episodes))
		default:
			size = sizeText(r.Size)
		}
		if pack != "" {
			pack = details(pack, sizeText(r.Size))
		}
	}

	title := r.Title
	if r.Playback.Episode > 0 {
		title += fmt.Sprintf(" S%02dE%02d", r.Playback.Season, r.Playback.Episode)
	} else if info.Year != "" {
		title += " (" + info.Year + ")"
	}
	tracker := shortName(r.Tracker)
	if group := shortName(info.Group); group != "" && !strings.EqualFold(group, tracker) {
		title += " — " + group
	}

	status := "TorBox cached"
	if !r.Cached {
		status = "Add to TorBox"
	}
	seeds := fmt.Sprintf("%d seeds", r.Seeds)
	if r.Seeds == 1 {
		seeds = "1 seed"
	}

	specs := details(info.Network, strings.ToUpper(info.Container), strings.ReplaceAll(info.BitDepth, "bit", "-bit"),
		strings.Join(info.HDR, "/"), audioText(info))
	languages := languageText(r)
	// Give longer language lists a line of their own in the narrow stream panel.
	const lineLength = 40
	if combined := details(specs, languages); languages != "" && utf8.RuneCountInString(combined) <= lineLength {
		specs, languages = combined, ""
	} else if line := details(title, specs); utf8.RuneCountInString(line) <= lineLength {
		title, specs = line, ""
	}
	lines := []string{title, specs, languages, pack, details(status, tracker, seeds)}
	return videoStream{
		Name:          cmp.Or(details(quality, codecText(info.Codec), size), "TorBox"),
		Description:   strings.Join(slices.DeleteFunc(lines, empty), "\n"),
		URL:           url,
		BehaviorHints: behaviorHints{NotWebReady: true, VideoSize: r.VideoSize},
	}
}

// Keep links, line breaks and unparsed release names out of short fields.
func shortName(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 24 || strings.ContainsAny(s, "\r\n\t:/\\?&=") {
		return ""
	}
	return s
}

func empty(s string) bool { return s == "" }

func details(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, empty), " · ")
}

func audioText(info release.Info) string {
	var tracks []string
	for _, codec := range info.Audio {
		switch codec {
		case "OPUS":
			codec = "Opus"
		case "DDP", "EAC3":
			codec = "DD+"
		case "AC3":
			codec = "DD"
		}
		if !slices.Contains(tracks, codec) {
			tracks = append(tracks, codec)
		}
	}
	if len(tracks) == 0 {
		return ""
	}
	if len(info.Channels) > 0 {
		tracks[0] += " " + info.Channels[0]
	}
	return strings.Join(tracks, " / ")
}

func codecText(codec string) string {
	switch strings.ToLower(codec) {
	case "h265", "x265", "hevc":
		return "HEVC"
	case "h264", "x264", "avc":
		return "H.264"
	default:
		return strings.ToUpper(codec)
	}
}

var languageNames = map[string]string{
	"en": "English", "ja": "Japanese", "fr": "French", "es": "Spanish", "de": "German",
	"it": "Italian", "pt": "Portuguese", "ko": "Korean", "zh": "Chinese", "ru": "Russian",
	"hi": "Hindi", "ta": "Tamil", "te": "Telugu", "ml": "Malayalam", "kn": "Kannada",
	"bn": "Bengali", "ur": "Urdu", "ar": "Arabic", "pa": "Punjabi", "mr": "Marathi",
}

func languageText(r stream.Result) string {
	var names []string
	var tracks string
	for _, lang := range r.Info.Languages {
		switch lang {
		case "dual audio":
			tracks = "Dual audio"
		case "multi audio":
			tracks = "Multi audio"
		default:
			if len(lang) == 2 {
				names = append(names, cmp.Or(languageNames[lang], strings.ToUpper(lang)))
			}
		}
	}
	if len(names) > 0 {
		tracks = strings.Join(names, ", ")
	} else if tracks == "" && r.Info.Dubbed {
		tracks = "Dubbed"
	}
	if r.EnglishSubs {
		return details(tracks, "EN subs")
	}
	if r.Info.Subbed {
		return details(tracks, "Subbed")
	}
	return tracks
}

func sizeText(bytes uint64) string {
	switch {
	case bytes == 0:
		return ""
	case bytes >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(bytes)/(1<<30))
	default:
		return fmt.Sprintf("%.0f MiB", float64(bytes)/(1<<20))
	}
}
