package jackett

import (
	"context"
	"errors"
	"strings"
	"time"
)

var errSearchBudget = errors.New("Jackett search deadline reached")

const (
	discoveryTTL = time.Minute
	failureLimit = 2
	cooldown     = 2 * time.Minute
)

type indexerFailures struct {
	count int
	until time.Time
}

func (j *Client) configuredIndexers(ctx context.Context) ([]string, error) {
	j.mu.Lock()
	if time.Now().Before(j.refreshAt) {
		ids := j.indexers
		j.mu.Unlock()
		return ids, nil
	}
	j.mu.Unlock()

	// Only use /all for local metadata. Never submit a search to it.
	indexers, err := j.client.ListIndexers(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(indexers))
	for _, indexer := range indexers {
		id := indexer.ID
		if id == "" || id == "all" || strings.EqualFold(indexer.Configured, "false") {
			continue
		}
		ids = append(ids, id)
	}
	j.mu.Lock()
	j.indexers = ids
	j.refreshAt = time.Now().Add(discoveryTTL)
	j.mu.Unlock()
	return ids, nil
}

func (j *Client) coolingDown(id string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return time.Now().Before(j.failures[id].until)
}

func (j *Client) recordLookup(id string, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err == nil {
		delete(j.failures, id)
		return
	}
	state := j.failures[id]
	state.count++
	if state.count >= failureLimit {
		state.until = time.Now().Add(cooldown)
	}
	j.failures[id] = state
}
