// Package cache defines the Redis operations shared by TMDB and Jackett.
package cache

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

type Store interface {
	StringStore
	HashStore
}

type StringStore interface {
	Get(context.Context, string) *redis.StringCmd
	Set(context.Context, string, any, time.Duration) *redis.StatusCmd
}

type HashStore interface {
	HGet(context.Context, string, string) *redis.StringCmd
	HSetEXWithArgs(context.Context, string, *redis.HSetEXOptions, ...string) *redis.IntCmd
}
