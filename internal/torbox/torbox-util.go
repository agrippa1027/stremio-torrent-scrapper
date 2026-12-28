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
	var best, unmarked *TorrentFile
	videos := 0
	for i := range files {
		file := &files[i]
		name := file.videoName()
		if name == "" {
			continue
		}
		videos++

		matches, noMarkers := p.matchVideo(name)
		if noMarkers {
			unmarked = file
		}
		if matches && (best == nil || file.Size > best.Size) {
			best = file
		}
	}

	if best != nil {
		return *best, true
	}
	if p.SingleEpisode && videos == 1 && unmarked != nil {
		return *unmarked, true
	}
	return TorrentFile{}, false
}

func (f TorrentFile) videoName() string {
	name := f.Name
	if !release.IsVideoFile(name) {
		name = f.ShortName
	}
	if !release.IsVideoFile(name) || release.IsSampleFile(f.Name) || release.IsSampleFile(f.ShortName) {
		return ""
	}
	return name
}

func (p Playback) matchVideo(name string) (matches, unmarked bool) {
	if p.Episode <= 0 {
		return true, false
	}
	info := release.ParseFile(name)
	matches = release.MatchesEpisode(info, p.Season, p.Episode)
	unmarked = info.Error() == nil && len(info.Seasons) == 0 && len(info.Episodes) == 0
	return matches, unmarked
}
