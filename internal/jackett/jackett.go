package jackett

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	jackett "github.com/webtor-io/go-jackett"
)

type Client struct {
	client *jackett.Client
}

func New(opt Options, httpClient *http.Client) (*Client, error) {
	if strings.TrimSpace(opt.APIKey) == "" {
		return nil, errors.New("missing Jackett API key")
	}
	if strings.TrimSpace(opt.BaseURL) == "" {
		return nil, errors.New("missing Jackett base URL")
	}
	if opt.Timeout <= 0 {
		return nil, errors.New("Jackett timeout must be positive")
	}
	if httpClient == nil {
		return nil, errors.New("HTTP client is required")
	}
	// go-jackett wraps the supplied client's transport. Keep that change local.
	client := *httpClient
	client.Timeout = time.Duration(opt.Timeout) * time.Second
	j, err := jackett.New(jackett.Settings{
		ApiURL: opt.BaseURL,
		ApiKey: opt.APIKey,
		Client: &client,
	})
	if err != nil {
		return nil, err
	}
	return &Client{client: j}, nil
}

func (j *Client) Search(ctx context.Context, query SearchQuery) ([]Torrent, error) {
	var req, packs *jackett.FetchRequest
	switch query.Type {
	case QTypeMovie:
		req = jackett.NewMovieSearch().WithQuery(query.Title).Build()
	case QTypeSeries:
		tv := jackett.NewTVSearch().WithQuery(query.Title).WithSeason(uint(query.Season))
		req = tv.WithEpisode(uint(query.Episode)).Build()
		if query.IncludePacks {
			packs = tv.Build()
		}
	default:
		return nil, fmt.Errorf("unsupported search type: %s", query.Type)
	}

	// Some indexers exclude all season packs when given an episode number.
	var extra []jackett.Result
	var packErr error
	var wg sync.WaitGroup
	if packs != nil {
		wg.Go(func() {
			extra, packErr = j.client.Fetch(ctx, packs)
		})
	}
	results, err := j.client.Fetch(ctx, req)
	wg.Wait()
	results = append(results, extra...)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(results) == 0 && (err != nil || packErr != nil) {
		// Library errors may contain the entire response and private tracker URLs.
		return nil, errors.New("Jackett search failed")
	}

	out := make([]Torrent, 0, len(results))
	for _, result := range results {
		magnet := result.MagnetURI
		if magnet == "" && strings.HasPrefix(result.Link, "magnet:?") {
			magnet = result.Link
		}
		out = append(out, Torrent{
			Title:      result.Title,
			InfoHash:   result.InfoHash,
			Magnet:     magnet,
			Size:       result.Size,
			Tracker:    result.Tracker,
			Files:      result.Files,
			Seeds:      result.Seeders,
			Categories: result.Categories,
			Freeleech:  result.DownloadVolumeFactor == 0,
		})
	}
	return out, nil
}
