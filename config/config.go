package config

import "charm.land/log/v2"

type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Manifest ManifestConfig `yaml:"manifest"`
	Torbox   TorboxConfig   `yaml:"torbox"`
	TMDB     TMDBOptions    `yaml:"tmdb"`
	Jackett  JackettConfig  `yaml:"jackett"`
	Redis    RedisConfig    `yaml:"redis"`
	Filter   FilterConfig   `yaml:"filter"`
}

type ServerConfig struct {
	Port     int       `yaml:"port"`
	LogLevel log.Level `yaml:"-"`
}

type ManifestConfig struct {
	ID          string   `yaml:"id" json:"id"`
	Version     string   `yaml:"version" json:"version"`
	Name        string   `yaml:"name" json:"name"`
	Description string   `yaml:"description" json:"description"`
	Resources   []string `yaml:"resources" json:"resources"`
	Types       []string `yaml:"types" json:"types"`
	LegacyTypes []string `yaml:"type" json:"-"`
	Catalogs    []any    `yaml:"catalogs" json:"catalogs"`
	Logo        string   `yaml:"logo" json:"logo,omitempty"`
}

type TorboxConfig struct {
	APIKey     string `yaml:"-" json:"-"`
	BaseURL    string `yaml:"baseurl"`
	CachedOnly bool   `yaml:"cachedonly"`
	Timeout    int    `yaml:"timeout"`
}

type TMDBOptions struct {
	APIKey         string `yaml:"-" json:"-"`
	BaseURL        string `yaml:"baseurl"`
	TimeoutSeconds int    `yaml:"timeout"`
}

type JackettConfig struct {
	APIKey  string `yaml:"-" json:"-"`
	BaseURL string `yaml:"baseurl"`
}

type RedisConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	DB       int    `yaml:"db"`
	Username string `yaml:"-" json:"-"`
	Password string `yaml:"-" json:"-"`
}

type FilterConfig struct {
	MaxResults          int      `yaml:"maxresults"`
	MinSeeders          uint     `yaml:"minseeders"`
	MinPerEpisodeMB     uint64   `yaml:"minperepisodemb"`
	MaxPerEpisodeMB     uint64   `yaml:"maxperepisodemb"`
	DefaultEpisodeCount int      `yaml:"defaultepisodecount"`
	AllowSeasonPacks    bool     `yaml:"allowseasonpacks"`
	AllowSeriesPacks    bool     `yaml:"allowseriespacks"`
	RequireTitleMatch   bool     `yaml:"requiretitlematch"`
	AllowTrashQuality   bool     `yaml:"allowtrashquality"`
	AllowAdult          bool     `yaml:"allowadult"`
	TrashQualities      []string `yaml:"trashqualities"`
	MinResolution       string   `yaml:"minresolution"`
}

// Decode over defaults so explicit false values survive.
func Defaults() Config {
	return Config{
		Server: ServerConfig{Port: 8080, LogLevel: log.InfoLevel},
		Manifest: ManifestConfig{
			ID: "com.scrapper", Version: "0.1.0", Name: "Scrapper",
			Resources: []string{"stream"}, Types: []string{"movie", "series"}, Catalogs: []any{},
		},
		Jackett: JackettConfig{BaseURL: "http://localhost:9117"},
		TMDB:    TMDBOptions{BaseURL: "https://api.themoviedb.org/3", TimeoutSeconds: 30},
		Torbox:  TorboxConfig{BaseURL: "https://api.torbox.app/v1/api", CachedOnly: true, Timeout: 30},
		Redis:   RedisConfig{Port: 6379},
		Filter: FilterConfig{
			MaxResults: 30, MinPerEpisodeMB: 50, MaxPerEpisodeMB: 20000,
			DefaultEpisodeCount: 10, AllowSeasonPacks: true, AllowSeriesPacks: true,
			RequireTitleMatch: true,
			TrashQualities:    []string{"cam", "ts", "telesync", "telecine", "hdcam", "screener", "scr", "workprint", "r5", "hdtc", "hdts", "tc"},
		},
	}
}
