package torbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/log/v2"
	"github.com/redis/go-redis/v9"
)

const torrentIDTTL = 24 * time.Hour

func torrentPrefix(opts Options) string {
	// Torrent IDs belong to an account. Keep credentials out of Redis keys.
	account := sha256.Sum256([]byte(opts.BaseURL + "\x00" + opts.APIKey))
	return fmt.Sprintf("torbox:%x:", account[:8])
}

type torrentRef struct {
	id     int
	cached bool
}

func (c *Client) torrentID(ctx context.Context, p Playback, staleID int) (torrentRef, error) {
	if p.Hash == "" || c.redis == nil {
		id, err := c.createOrFindTorrent(ctx, p)
		return torrentRef{id: id}, err
	}

	// Share the lookup and add across episodes, keeping download links per file.
	key := c.torrentPrefix + strings.ToLower(p.Hash)
	flight := fmt.Sprintf("%s:%t:%d", key, p.CachedOnly, staleID)
	result := c.adds.DoChan(flight, func() (any, error) {
		id, err := c.redis.Get(ctx, key).Int()
		if err == nil && id > 0 && id != staleID {
			return torrentRef{id: id, cached: true}, nil
		}
		if err != nil && !errors.Is(err, redis.Nil) && ctx.Err() == nil {
			log.FromContext(ctx).Warn("TorBox torrent ID cache unavailable")
		}

		id, err = c.createOrFindTorrent(ctx, p)
		if err != nil {
			return nil, err
		}
		if err := c.redis.Set(ctx, key, strconv.Itoa(id), torrentIDTTL).Err(); err != nil {
			log.FromContext(ctx).Warn("failed to cache TorBox torrent ID")
		}
		return torrentRef{id: id}, nil
	})
	select {
	case <-ctx.Done():
		return torrentRef{}, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return torrentRef{}, r.Err
		}
		return r.Val.(torrentRef), nil
	}
}

func (c *Client) createOrFindTorrent(ctx context.Context, p Playback) (int, error) {
	id, err := c.createTorrent(ctx, p.Magnet, p.CachedOnly)
	if apiErr, ok := errors.AsType[*APIError](err); ok && strings.EqualFold(apiErr.Code, "DUPLICATE_ITEM") {
		id, err = c.findTorrentByHash(ctx, p.Hash)
	}
	if err == nil && id <= 0 {
		return 0, errTorrentNotFound
	}
	return id, err
}

func torrentMissing(err error) bool {
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return strings.EqualFold(apiErr.Code, "ITEM_NOT_FOUND") || strings.EqualFold(apiErr.Code, "NOT_OWNER")
	}
	return errors.Is(err, errTorrentNotFound)
}
