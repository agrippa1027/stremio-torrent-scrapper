package torbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	baseURL *url.URL
	apiKey  string
	http    *http.Client
	timeout time.Duration
}

type Options struct {
	APIKey  string
	BaseURL string
	Timeout int
}

type APIError struct {
	Code   string
	Detail string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("TorBox %s: %s", e.Code, e.Detail)
}

type TorrentFile struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
	Size      int64  `json:"size"`
}

type Torrent struct {
	ID              int           `json:"id"`
	Hash            string        `json:"hash"`
	DownloadPresent bool          `json:"download_present"`
	Files           []TorrentFile `json:"files"`
}

func New(opts Options, httpClient *http.Client) (*Client, error) {
	if strings.TrimSpace(opts.APIKey) == "" {
		return nil, errors.New("missing TorBox API key")
	}
	if opts.Timeout <= 0 {
		return nil, errors.New("TorBox timeout must be positive")
	}
	base, err := url.Parse(opts.BaseURL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, errors.New("invalid TorBox base URL")
	}
	if httpClient == nil {
		return nil, errors.New("HTTP client is required")
	}
	return &Client{
		baseURL: base,
		apiKey:  opts.APIKey,
		http:    httpClient,
		timeout: time.Duration(opts.Timeout) * time.Second,
	}, nil
}

// CheckCached returns only cached hashes. TorBox may omit the file list.
func (c *Client) CheckCached(ctx context.Context, hashes []string, listFiles bool) (map[string][]TorrentFile, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	result := make(map[string][]TorrentFile)
	if len(hashes) == 0 {
		return result, nil
	}
	q := url.Values{
		"hash":       {strings.Join(hashes, ",")},
		"format":     {"list"},
		"list_files": {strconv.FormatBool(listFiles)},
	}
	var raw json.RawMessage
	if err := c.doJSON(ctx, "checkcached", q, nil, "", &raw); err != nil {
		return nil, err
	}
	if len(raw) > 0 && raw[0] == '{' {
		var byHash map[string]Torrent
		if err := json.Unmarshal(raw, &byHash); err != nil {
			return nil, err
		}
		for hash, item := range byHash {
			result[strings.ToLower(hash)] = item.Files
		}
	} else {
		var items []Torrent
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		for _, item := range items {
			result[strings.ToLower(item.Hash)] = item.Files
		}
	}
	return result, nil
}

func (c *Client) createTorrent(ctx context.Context, magnet string, cachedOnly bool) (int, error) {
	var result struct {
		TorrentID int `json:"torrent_id"`
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("magnet", magnet); err != nil {
		return 0, err
	}
	if cachedOnly {
		if err := writer.WriteField("add_only_if_cached", "true"); err != nil {
			return 0, err
		}
	}
	if err := writer.Close(); err != nil {
		return 0, err
	}
	err := c.doJSON(ctx, "createtorrent", nil, body, writer.FormDataContentType(), &result)
	if err != nil {
		return 0, err
	}
	if result.TorrentID <= 0 {
		return 0, errors.New("missing TorBox torrent ID")
	}
	return result.TorrentID, nil
}

func (c *Client) getTorrent(ctx context.Context, id int) (Torrent, error) {
	q := url.Values{"id": {strconv.Itoa(id)}, "bypass_cache": {"true"}}
	var item Torrent
	if err := c.doJSON(ctx, "myitem", q, nil, "", &item); err != nil {
		return Torrent{}, err
	}
	if item.ID != id {
		return Torrent{}, errors.New("TorBox torrent not found")
	}
	return item, nil
}

func (c *Client) findTorrentByHash(ctx context.Context, hash string) (int, error) {
	const pageSize = 100
	for offset := 0; ; offset += pageSize {
		q := url.Values{
			"limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(offset)},
			"files": {"false"}, "bypass_cache": {"true"},
		}
		var list []Torrent
		if err := c.doJSON(ctx, "mylist", q, nil, "", &list); err != nil {
			return 0, err
		}
		for _, t := range list {
			if strings.EqualFold(t.Hash, hash) {
				return t.ID, nil
			}
		}
		if len(list) < pageSize {
			return 0, errors.New("duplicate torrent missing from TorBox account")
		}
	}
}

func (c *Client) requestDownload(ctx context.Context, torrentID, fileID int) (string, error) {
	q := url.Values{
		"token": {c.apiKey}, "torrent_id": {strconv.Itoa(torrentID)},
		"file_id": {strconv.Itoa(fileID)}, "redirect": {"false"},
	}
	var result string
	if err := c.doJSON(ctx, "requestdl", q, nil, "", &result); err != nil {
		return "", err
	}
	link, err := url.Parse(result)
	if err != nil || link.Host == "" || (link.Scheme != "https" && link.Scheme != "http") {
		return "", errors.New("invalid TorBox download URL")
	}
	return result, nil
}

func (c *Client) doJSON(ctx context.Context, endpoint string, query url.Values, body io.Reader, contentType string, out any) error {
	u := c.baseURL.JoinPath("torrents", endpoint)
	u.RawQuery = query.Encode()
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		// requestdl uses a query token. Do not propagate the request URL.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("TorBox %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	var wrapper struct {
		Success bool            `json:"success"`
		Error   string          `json:"error"`
		Detail  string          `json:"detail"`
		Data    json.RawMessage `json:"data"`
	}
	err = json.NewDecoder(resp.Body).Decode(&wrapper)
	if wrapper.Error != "" {
		return &APIError{Code: wrapper.Error, Detail: wrapper.Detail}
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("TorBox %s: HTTP %d", endpoint, resp.StatusCode)
	}
	if err != nil {
		return fmt.Errorf("decode TorBox %s: %w", endpoint, err)
	}
	if !wrapper.Success {
		return &APIError{Code: wrapper.Error, Detail: wrapper.Detail}
	}
	return json.Unmarshal(wrapper.Data, out)
}
