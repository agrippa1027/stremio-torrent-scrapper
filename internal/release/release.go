// Package release parses both Jackett titles and files inside TorBox torrents.
package release

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	ptt "github.com/MunifTanjim/go-ptt"
)

type Info = ptt.Result

var av1 = regexp.MustCompile(`(?i)\bav1\b`)

func Parse(name string) *Info {
	info := ptt.Parse(name)
	if info.Resolution == "4k" {
		info.Resolution = "2160p"
	}
	// go-ptt v0.14 doesn't recognize this codec tag.
	if info.Codec == "" && av1.MatchString(name) {
		info.Codec = "av1"
	}
	return info
}

func ParseFile(name string) *Info {
	name = strings.ReplaceAll(name, "\\", "/")
	file := path.Base(name)
	info := Parse(strings.TrimSuffix(file, path.Ext(file)))
	if len(info.Seasons) > 0 || len(info.Episodes) == 0 {
		return info
	}

	// An episode number alone can be disambiguated by its season folder.
	dir := path.Dir(name)
	if dir == "." {
		return info
	}
	parent := Parse(path.Base(dir))
	if len(parent.Seasons) == 1 && len(parent.Episodes) == 0 {
		info.Seasons = parent.Seasons
	}
	return info
}

func MatchesEpisode(info *Info, season, episode int) bool {
	return slices.Contains(info.Seasons, season) && slices.Contains(info.Episodes, episode)
}

var titleReplacer = strings.NewReplacer("’", "", "'", "", "&", " and ")

func NormalizeTitle(s string) string {
	s = titleReplacer.Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

func MatchesTitle(title, wanted string) bool {
	name := NormalizeTitle(title)
	if name == "" || wanted == "" {
		return false
	}
	if name == wanted {
		return true
	}
	// Only allow recognized release suffixes. A substring can be a different show.
	if extra, ok := strings.CutPrefix(name, wanted+" "); ok {
		return slices.Contains([]string{"us", "uk", "au", "complete", "complete series"}, extra)
	}
	return false
}

func IsVideoFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mkv", ".mp4", ".avi", ".mov", ".m4v", ".ts", ".webm", ".flv", ".mpg", ".mpeg", ".wmv", ".m2ts":
		return true
	}
	return false
}

func IsArchive(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".rar", ".zip", ".iso", ".7z":
		return true
	}
	return false
}

// A trailer or extras directory and a trailing sample tag identify bonus
// material. The same word at the start of a series title can be legitimate.
var samplePattern = regexp.MustCompile(`(?i)(^|[/\\])(samples?|trailers?|extras)([/\\]|$)|[ ._\-](samples?|trailers?|extras)$`)

func IsSampleFile(name string) bool {
	if IsVideoFile(name) {
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	return samplePattern.MatchString(name)
}
