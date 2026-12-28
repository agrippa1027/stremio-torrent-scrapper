package torbox

import (
	"context"
	"errors"

	"scrapper/internal/release"
)

var (
	ErrNotReady        = errors.New("torrent is not ready")
	ErrNoFile          = errors.New("no matching video file")
	errTorrentNotFound = errors.New("TorBox torrent not found")
)

// Playback is created from a filtered search result and kept server-side.
type Playback struct {
	Hash          string
	Magnet        string
	CachedOnly    bool
	CachedFileID  *int
	Season        int
	Episode       int
	SingleEpisode bool
	SeriesTitle   string
}

func (c *Client) Resolve(ctx context.Context, p Playback) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	ref, err := c.torrentID(ctx, p, 0)
	if err != nil {
		return "", err
	}
	link, err := c.resolveFile(ctx, p, ref.id)
	if !ref.cached || !torrentMissing(err) {
		return link, err
	}

	// The torrent may have been removed from the account since the last play.
	ref, err = c.torrentID(ctx, p, ref.id)
	if err != nil {
		return "", err
	}
	return c.resolveFile(ctx, p, ref.id)
}

func (c *Client) resolveFile(ctx context.Context, p Playback, id int) (string, error) {
	// Assume checkcached file IDs stay valid for requestdl after adding or
	// reusing a torrent. Revisit this shortcut if TorBox remaps IDs.
	if p.CachedFileID != nil {
		return c.requestDownload(ctx, id, *p.CachedFileID)
	}

	torrent, err := c.getTorrent(ctx, id)
	if err != nil {
		return "", err
	}
	if !torrent.DownloadPresent {
		return "", ErrNotReady
	}
	file, ok := p.SelectFile(torrent.Files)
	if !ok || file.ID == nil {
		return "", ErrNoFile
	}
	return c.requestDownload(ctx, torrent.ID, *file.ID)
}

// SelectFile picks a video at search time or during playback if no ID was available.
func (p Playback) SelectFile(files []TorrentFile) (TorrentFile, bool) {
	var best, unmarked, absolute *TorrentFile
	var numberedSibling bool
	absoluteMatches := 0
	title := release.NormalizeTitle(p.SeriesTitle)
	videos := 0
	for i := range files {
		file := &files[i]
		name := file.VideoName()
		if name == "" {
			continue
		}
		videos++

		var info *release.Info
		if p.Episode > 0 {
			info = release.ParseFile(name)
		}
		if info == nil || release.MatchesEpisode(info, p.Season, p.Episode) {
			if best == nil || file.Size > best.Size {
				best = file
			}
			continue
		}
		if info.Error() != nil || len(info.Seasons) > 0 {
			continue
		}
		if len(info.Episodes) == 0 {
			unmarked = file
			continue
		}

		// Some packs use absolute numbering ("Show - 094"). Only season
		// one needs no offset. Require the same title, another numbered
		// video and a unique target. Explicit season markers take priority.
		if p.Season != 1 || p.SingleEpisode || title == "" || len(info.Episodes) != 1 ||
			release.NormalizeTitle(info.Title) != title {
			continue
		}
		if info.Episodes[0] == p.Episode {
			absoluteMatches++
			absolute = file
		} else {
			numberedSibling = true
		}
	}

	if best != nil {
		return *best, true
	}
	if absoluteMatches == 1 && numberedSibling {
		return *absolute, true
	}
	if p.SingleEpisode && videos == 1 && unmarked != nil {
		return *unmarked, true
	}
	return TorrentFile{}, false
}

// VideoName returns a usable video path, excluding samples and extras.
func (f TorrentFile) VideoName() string {
	name := f.Name
	if !release.IsVideoFile(name) {
		name = f.ShortName
	}
	if !release.IsVideoFile(name) || release.IsSampleFile(f.Name) || release.IsSampleFile(f.ShortName) {
		return ""
	}
	return name
}
