package jackett

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"charm.land/log/v2"
	"github.com/redis/go-redis/v9"
	jackett "github.com/webtor-io/go-jackett"
)

const resultTTL = 30 * time.Minute

func cacheKey(imdbID string, req *jackett.FetchRequest) string {
	if req.TV == nil {
		return "jackett:" + imdbID
	}
	// A season lookup has no episode, even when triggered by an episode search.
	if req.TV.Episode == 0 {
		return fmt.Sprintf("jackett:%s:%d", imdbID, req.TV.Season)
	}
	return fmt.Sprintf("jackett:%s:%d:%d", imdbID, req.TV.Season, req.TV.Episode)
}

func (j *Client) cachedResults(ctx context.Context, imdbID, indexer string, req *jackett.FetchRequest) (string, []Torrent) {
	if j.redis == nil || imdbID == "" {
		return "", nil
	}
	key := cacheKey(imdbID, req)
	data, err := j.redis.HGet(ctx, key, indexer).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) && ctx.Err() == nil {
			log.FromContext(ctx).Warn("Jackett cache unavailable")
		}
		return key, nil
	}
	var results []Torrent
	if err := json.Unmarshal(data, &results); err != nil {
		log.FromContext(ctx).Warn("invalid Jackett cache entry")
		return key, nil
	}
	return key, results
}

func (j *Client) cacheResults(ctx context.Context, key, indexer string, results []Torrent) {
	data, err := json.Marshal(results)
	if err == nil {
		// Refresh only this indexer's field, leaving other indexers' TTLs intact.
		err = j.redis.HSetEXWithArgs(ctx, key, &redis.HSetEXOptions{
			ExpirationType: redis.HSetEXExpirationEX,
			ExpirationVal:  int64(resultTTL / time.Second),
		}, indexer, string(data)).Err()
	}
	if err != nil && ctx.Err() == nil {
		log.FromContext(ctx).Warn("failed to cache Jackett results")
	}
}
