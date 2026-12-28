package torbox

import (
	"context"
	"errors"
	"strings"

	"scrapper/internal/release"
)

var (
	ErrNotReady = errors.New("torrent is not ready")
	ErrNoFile   = errors.New("no matching video file")
)

// Playback is created from a filtered search result and kept server-side.
type Playback struct {
	Hash          string
	Magnet        string
	CachedOnly    bool
	Season        int
	Episode       int
	SingleEpisode bool
}

func (c *Client) Resolve(ctx context.Context, p Playback) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	id, err := c.createTorrent(ctx, p.Magnet, p.CachedOnly)
	var apiErr *APIError
	if errors.As(err, &apiErr) && strings.EqualFold(apiErr.Code, "DUPLICATE_ITEM") {
		id, err = c.findTorrentByHash(ctx, p.Hash)
	}
	if err != nil {
		return "", err
	}
	torrent, err := c.getTorrent(ctx, id)
	if err != nil {
		return "", err
	}
	if !torrent.DownloadPresent {
		return "", ErrNotReady
	}
	file, ok := p.SelectFile(torrent.Files)
	if !ok {
		return "", ErrNoFile
	}
	return c.requestDownload(ctx, torrent.ID, file.ID)
}

// SelectFile is used both to screen cached packs and to resolve the actual
// TorBox file ID on play. File ID zero is valid.
func (p Playback) SelectFile(files []TorrentFile) (TorrentFile, bool) {
	var best, single TorrentFile
	var found, unmarked bool
	videos := 0
	for _, f := range files {
		name := f.Name
		if !release.IsVideoFile(name) {
			name = f.ShortName
		}
		if !release.IsVideoFile(name) || release.IsSampleFile(f.Name) || release.IsSampleFile(f.ShortName) {
			continue
		}
		videos++
		if p.Episode > 0 {
			info := release.ParseFile(name)
			if !release.MatchesEpisode(info, p.Season, p.Episode) {
				if info.Error() == nil && len(info.Seasons) == 0 && len(info.Episodes) == 0 {
					single, unmarked = f, true
				}
				continue
			}
		}
		if !found || f.Size > best.Size {
			best, found = f, true
		}
	}
	if !found && p.SingleEpisode && videos == 1 && unmarked {
		return single, true
	}
	return best, found
}
