package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"charm.land/log/v2"
	"github.com/redis/go-redis/v9"

	"scrapper/internal/cache"
)

func New(opts Options, httpClient *http.Client, redisClient cache.StringStore, logger *log.Logger) (*Client, error) {
	if strings.TrimSpace(opts.APIKey) == "" {
		return nil, fmt.Errorf("missing TMDB API key")
	}
	if opts.TimeoutSeconds <= 0 {
		return nil, errors.New("TMDB timeout must be positive")
	}

	parsed, err := url.Parse(opts.BaseURL)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("invalid TMDB base URL")
	}

	if httpClient == nil {
		return nil, fmt.Errorf("http client is required")
	}

	if logger == nil {
		return nil, errors.New("TMDB logger is required")
	}
	return &Client{
		host:    parsed,
		key:     opts.APIKey,
		http:    httpClient,
		redis:   redisClient,
		timeout: time.Duration(opts.TimeoutSeconds) * time.Second,
		logger:  logger,
	}, nil
}

func (c *Client) TitleByIMDB(ctx context.Context, imdbID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	imdbID = strings.TrimSpace(imdbID)
	if imdbID == "" {
		return "", fmt.Errorf("imdb id is required")
	}

	start := time.Now()
	cached, err := c.cachedTitle(ctx, imdbID)
	if err != nil {
		return "", err
	}
	if cached != "" {
		c.logger.Debug("TMDB title cache hit", "id", imdbID, "duration", time.Since(start))
		return cached, nil
	}

	findRequest, err := c.newFindRequest(ctx, imdbID)
	if err != nil {
		return "", fmt.Errorf("failed to create find request: %w", err)
	}

	resp, err := c.http.Do(findRequest)
	if err != nil {
		return "", fmt.Errorf("failed to send find request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status: %s for request: %s", resp.Status, findRequest.URL)
	}

	var result findResponse

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode TMDB find response: %w", err)
	}

	title := strings.TrimSpace(result.title())
	c.logger.Debug("TMDB lookup finished", "id", imdbID, "found", title != "", "duration", time.Since(start))
	if title == "" || c.redis == nil {
		return title, nil
	}

	if err := c.redis.Set(ctx, imdbID, title, 24*time.Hour).Err(); err != nil {
		c.logger.Warn("cache title", "error", err)
	}

	return title, nil
}

func (c *Client) cachedTitle(ctx context.Context, imdbID string) (string, error) {
	if c.redis == nil {
		return "", nil
	}

	title, err := c.redis.Get(ctx, imdbID).Result()
	if err == nil && title != "" {
		return title, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil && !errors.Is(err, redis.Nil) {
		c.logger.Warn("title cache unavailable", "error", err)
	}
	return "", nil
}

func (c *Client) newFindRequest(
	ctx context.Context,
	imdbID string,
) (*http.Request, error) {
	endpoint := *c.host
	endpoint.Path = path.Join(endpoint.Path, "find", imdbID)

	query := endpoint.Query()
	query.Set("external_source", "imdb_id")
	endpoint.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		endpoint.String(),
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("create TMDB find request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")

	return req, nil
}

func (r findResponse) title() string {
	if len(r.MovieResults) > 0 {
		return r.MovieResults[0].Title
	}
	if len(r.TVResults) > 0 {
		return r.TVResults[0].Title
	}
	return ""
}
