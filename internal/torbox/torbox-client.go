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
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"scrapper/internal/cache"
)

type Client struct {
	baseURL *url.URL
	apiKey  string
	http    *http.Client
	timeout time.Duration

	redis         cache.StringStore
	torrentPrefix string
	adds          singleflight.Group
}

type Options struct {
	APIKey  string
	BaseURL string
	Timeout int
	Cache   cache.StringStore
}

type APIError struct {
	Code   string
	Detail string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("TorBox %s: %s", e.Code, e.Detail)
}

type TorrentFile struct {
	ID        *int   `json:"id"` // Zero is a valid file ID. An omitted ID stays nil.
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
		baseURL:       base,
		apiKey:        opts.APIKey,
		http:          httpClient,
		timeout:       time.Duration(opts.Timeout) * time.Second,
		redis:         opts.Cache,
		torrentPrefix: torrentPrefix(opts),
	}, nil
}

// CheckCached returns only cached hashes. TorBox may omit the file list.
func (c *Client) CheckCached(ctx context.Context, hashes []string, listFiles bool) (map[string][]TorrentFile, error) {
	if len(hashes) == 0 {
		return map[string][]TorrentFile{}, nil
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	q := url.Values{
		"hash":       {strings.Join(hashes, ",")},
		"format":     {"list"},
		"list_files": {strconv.FormatBool(listFiles)},
	}
	var raw json.RawMessage
	if err := c.doJSON(ctx, "checkcached", q, nil, "", &raw); err != nil {
		return nil, err
	}

	// TorBox can return an object keyed by hash even with format=list.
	if len(raw) > 0 && raw[0] == '{' {
		return decodeCachedByHash(raw)
	}
	return decodeCachedList(raw)
}

func decodeCachedList(raw []byte) (map[string][]TorrentFile, error) {
	var items []Torrent
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	result := make(map[string][]TorrentFile, len(items))
	for _, item := range items {
		result[strings.ToLower(item.Hash)] = item.Files
	}
	return result, nil
}

func decodeCachedByHash(raw []byte) (map[string][]TorrentFile, error) {
	var byHash map[string]Torrent
	if err := json.Unmarshal(raw, &byHash); err != nil {
		return nil, err
	}
	result := make(map[string][]TorrentFile, len(byHash))
	for hash, item := range byHash {
		result[strings.ToLower(hash)] = item.Files
	}
	return result, nil
}

func writeTorrentFields(writer *multipart.Writer, magnet string, cachedOnly bool) error {
	if err := writer.WriteField("magnet", magnet); err != nil {
		return err
	}
	if !cachedOnly {
		return nil
	}
	return writer.WriteField("add_only_if_cached", "true")
}

func (c *Client) createTorrent(ctx context.Context, magnet string, cachedOnly bool) (int, error) {
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writeTorrentFields(writer, magnet, cachedOnly); err != nil {
		return 0, err
	}
	if err := writer.Close(); err != nil {
		return 0, err
	}

	var result struct {
		TorrentID int `json:"torrent_id"`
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
		return Torrent{}, errTorrentNotFound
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

		i := slices.IndexFunc(list, func(t Torrent) bool { return strings.EqualFold(t.Hash, hash) })
		if i >= 0 {
			return list[i].ID, nil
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
	// requestdl uses a query token. Do not propagate the request URL.
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	if err != nil {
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
