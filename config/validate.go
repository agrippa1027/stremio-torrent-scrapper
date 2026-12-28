package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func validPort(port int) bool {
	return port >= 1 && port <= 65535
}

func validBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if u.Port() != "" {
		port, err := strconv.Atoi(u.Port())
		return err == nil && validPort(port)
	}
	return true
}

// yaml.v3 drops null entries when decoding into []string.
func nonEmptyStrings(value any) bool {
	items, _ := value.([]any)
	for _, item := range items {
		s, _ := item.(string)
		if strings.TrimSpace(s) == "" {
			return false
		}
	}
	return len(items) > 0
}

func (cfg Config) validate(fields map[string]map[string]any) error {
	var errs []error
	check := func(ok bool, message string) {
		if !ok {
			errs = append(errs, errors.New(message))
		}
	}

	if _, ok := fields["server"]; ok {
		check(validPort(cfg.Server.Port), "server.port must be between 1 and 65535")
	}
	if _, ok := fields["redis"]; ok {
		check(strings.TrimSpace(cfg.Redis.Host) != "", "redis.host is required")
		check(validPort(cfg.Redis.Port), "redis.port must be between 1 and 65535")
		check(fields["redis"]["db"] != nil && cfg.Redis.DB >= 0, "redis.db must be specified and non-negative")
	}

	for _, service := range []struct {
		name, baseURL string
		timeout       int
	}{
		{"jackett", cfg.Jackett.BaseURL, cfg.Jackett.Timeout},
		{"tmdb", cfg.TMDB.BaseURL, cfg.TMDB.TimeoutSeconds},
		{"torbox", cfg.Torbox.BaseURL, cfg.Torbox.Timeout},
	} {
		check(validBaseURL(service.baseURL), service.name+".baseurl must be an absolute HTTP or HTTPS URL")
		check(service.timeout > 0 && int64(service.timeout) <= math.MaxInt64/int64(time.Second), service.name+".timeout must be a positive duration in seconds")
	}
	check(fields["torbox"]["cachedonly"] != nil, "torbox.cachedonly is required")

	m := cfg.Manifest
	check(strings.TrimSpace(m.ID) != "", "manifest.id is required")
	check(strings.TrimSpace(m.Name) != "", "manifest.name is required")
	check(strings.TrimSpace(m.Version) != "", "manifest.version is required")
	check(nonEmptyStrings(fields["manifest"]["resources"]) && slices.Contains(m.Resources, "stream"),
		"manifest.resources must list non-empty resource names including stream")
	check(nonEmptyStrings(fields["manifest"]["types"]), "manifest.types must list movie, series or both")
	for i, typ := range m.Types {
		check(typ == "movie" || typ == "series", fmt.Sprintf("manifest.types[%d] must be movie or series", i))
	}
	check(m.Catalogs != nil, "manifest.catalogs is required (use [] for no catalogs)")
	for i, item := range m.Catalogs {
		catalog, _ := item.(map[string]any)
		id, _ := catalog["id"].(string)
		typ, _ := catalog["type"].(string)
		check(strings.TrimSpace(id) != "" && strings.TrimSpace(typ) != "",
			fmt.Sprintf("manifest.catalogs[%d] must be an object with id and type (use [] for no catalogs)", i))
	}

	if fields["filter"] == nil {
		errs = append(errs, errors.New("filter section is required (see config.example.yml)"))
		return errors.Join(errs...)
	}
	f := cfg.Filter
	for _, key := range []string{
		"minseeders", "minperepisodemb", "allowseasonpacks", "allowseriespacks",
		"requiretitlematch", "allowtrashquality", "allowadult", "minresolution",
	} {
		check(fields["filter"][key] != nil, "filter."+key+" is required")
	}
	check(f.MaxResults > 0, "filter.maxresults must be positive")
	check(f.DefaultEpisodeCount > 0, "filter.defaultepisodecount must be positive")
	check(f.MaxPerEpisodeMB > 0 && f.MaxPerEpisodeMB <= math.MaxUint64>>20, "filter.maxperepisodemb must be a positive size in MiB")
	check(f.MinPerEpisodeMB <= f.MaxPerEpisodeMB, "filter.minperepisodemb cannot exceed filter.maxperepisodemb")
	check(slices.Contains([]string{"", "480p", "720p", "1080p", "2160p"}, f.MinResolution), "invalid filter.minresolution")
	check(nonEmptyStrings(fields["filter"]["trashqualities"]), "filter.trashqualities must list non-empty quality names")
	return errors.Join(errs...)
}
