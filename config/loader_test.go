package config

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"charm.land/log/v2"
	"gopkg.in/yaml.v3"
)

type configFile map[string]map[string]any

func setupConfig(t *testing.T) configFile {
	t.Helper()
	data, err := os.ReadFile("../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	var file configFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile("config.yml", data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JACKETT_API_KEY", "jackett-key")
	t.Setenv("TMDB_API_KEY", "tmdb-key")
	t.Setenv("TORBOX_API_KEY", "torbox-key")
	t.Setenv("PORT", "8123")
	t.Setenv("LOG_LEVEL", "info")
	unset(t, "REDIS_USERNAME", "REDIS_PASSWORD")
	return file
}

func unset(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "") // Restore the original environment on cleanup.
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func (file configFile) write(t *testing.T) {
	t.Helper()
	data, err := yaml.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config.yml", data, 0600); err != nil {
		t.Fatal(err)
	}
}

func expectLoadError(t *testing.T, names ...string) {
	t.Helper()
	_, err := Load()
	for _, name := range names {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("expected an error naming %s, got %v", name, err)
		}
	}
}

func TestExampleConfig(t *testing.T) {
	file := setupConfig(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Server.Port != 8123 || c.Server.LogLevel != log.InfoLevel ||
		!c.Torbox.CachedOnly || c.Jackett.Timeout != 30 || !slices.Contains(c.Filter.TrashQualities, "hdts") {
		t.Fatal("expected the environment and example settings")
	}
	if c.Manifest.Catalogs == nil || len(c.Manifest.Catalogs) != 0 {
		t.Fatalf("expected explicit empty catalogs, got %#v", c.Manifest.Catalogs)
	}

	delete(file, "redis")
	file["manifest"]["types"] = []string{"series"}
	file["torbox"]["cachedonly"] = false
	file["filter"]["allowseasonpacks"] = false
	file["filter"]["requiretitlematch"] = false
	file["filter"]["minperepisodemb"] = 0
	file.write(t)
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Redis != (RedisConfig{}) || !slices.Equal(c.Manifest.Types, []string{"series"}) ||
		c.Filter.AllowSeasonPacks || c.Filter.RequireTitleMatch || c.Torbox.CachedOnly || c.Filter.MinPerEpisodeMB != 0 {
		t.Fatal("explicit configuration was overridden")
	}
}

func TestMissingSettings(t *testing.T) {
	file := setupConfig(t)
	for section, fields := range file {
		for key, value := range fields {
			if section == "manifest" && key == "description" {
				continue
			}
			t.Run(section+"."+key, func(t *testing.T) {
				delete(fields, key)
				defer func() { fields[key] = value }()
				file.write(t)
				expectLoadError(t, section+"."+key)
			})
		}
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, tc := range []struct {
		field string
		value any
	}{
		{"manifest.id", "  "}, {"manifest.version", ""}, {"manifest.name", ""},
		{"manifest.resources", []string{}}, {"manifest.resources", []string{"stream", ""}}, {"manifest.types", []string{}},
		{"manifest.types", []any{"series", nil}},
		{"manifest.types", []string{"movie", ""}}, {"manifest.types", []string{"book"}},
		{"manifest.catalogs", nil}, {"manifest.catalogs", []string{""}}, {"manifest.catalogs", []any{nil}},
		{"filter.maxresults", 0}, {"filter.defaultepisodecount", -1}, {"filter.minperepisodemb", 25000},
		{"filter.maxperepisodemb", 0}, {"filter.minresolution", "bad"}, {"filter.minresolution", nil},
		{"filter.trashqualities", []string{""}}, {"filter.allowadult", nil},
		{"tmdb.timeout", 0}, {"torbox.timeout", -1}, {"jackett.timeout", 0},
		{"jackett.baseurl", "localhost"}, {"tmdb.baseurl", "https://:33"}, {"torbox.baseurl", "http://localhost:99999"},
		{"torbox.cachedonly", nil}, {"redis.host", " "}, {"redis.port", 65536}, {"redis.db", -1},
	} {
		t.Run(tc.field, func(t *testing.T) {
			file := setupConfig(t)
			section, key, _ := strings.Cut(tc.field, ".")
			file[section][key] = tc.value
			file.write(t)
			expectLoadError(t, tc.field)
		})
	}
}

func TestRejectUnknownYAML(t *testing.T) {
	file := setupConfig(t)
	file["manifest"]["type"] = []string{"series"}
	file["filter"]["maxresult"] = 5
	file["redis"]["password"] = "secret"
	file.write(t)
	expectLoadError(t, "type", "maxresult", "password")
}

func TestLegacyManifestFailsAtStartup(t *testing.T) {
	file := setupConfig(t)
	file["manifest"]["type"] = file["manifest"]["types"]
	delete(file["manifest"], "types")
	file["manifest"]["catalogs"] = []string{""}
	delete(file, "filter")
	file.write(t)
	expectLoadError(t, "field type", "manifest.types", "manifest.catalogs", "filter section")
}

func TestRejectExtraDocument(t *testing.T) {
	setupConfig(t)
	f, err := os.OpenFile("config.yml", os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString("\n---\nmanifest: {}\n"); err != nil {
		t.Fatal(err)
	}
	expectLoadError(t, "single YAML document")
}

func TestMissingSettingsReportedTogether(t *testing.T) {
	file := setupConfig(t)
	delete(file, "filter")
	delete(file["manifest"], "catalogs")
	file.write(t)
	unset(t, "PORT", "LOG_LEVEL", "JACKETT_API_KEY")
	expectLoadError(t, "filter section", "manifest.catalogs", "PORT", "LOG_LEVEL", "JACKETT_API_KEY")
}

func TestLoadPrecedence(t *testing.T) {
	file := setupConfig(t)
	file["server"] = map[string]any{"port": 8123}
	file["redis"] = map[string]any{"host": "cache", "port": 6380, "db": 2}
	file.write(t)
	unset(t, "PORT")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Server.Port != 8123 || c.Redis.Username != "" || c.Redis.Password != "" {
		t.Fatal("expected YAML port and no credentials from YAML")
	}

	unset(t, "TMDB_API_KEY", "LOG_LEVEL")
	if err := os.WriteFile(".env", []byte(`PORT=8124
LOG_LEVEL=debug
TMDB_API_KEY=file-key
JACKETT_API_KEY=ignored
REDIS_USERNAME=cache-user
REDIS_PASSWORD=' password #1 '
`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Server.Port != 8124 || c.Server.LogLevel != log.DebugLevel {
		t.Fatalf("unexpected server settings: %+v", c.Server)
	}
	if c.TMDB.APIKey != "file-key" || c.Jackett.APIKey != "jackett-key" || c.Torbox.APIKey != "torbox-key" {
		t.Fatal("unexpected API key precedence")
	}
	if c.Redis != (RedisConfig{Host: "cache", Port: 6380, DB: 2, Username: "cache-user", Password: " password #1 "}) {
		t.Fatal("expected Redis connection settings from YAML and credentials from .env")
	}
	if _, ok := os.LookupEnv("REDIS_PASSWORD"); ok {
		t.Fatal("Load exported .env credentials")
	}
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, yaml.Marshal} {
		data, err := marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{c.Jackett.APIKey, c.TMDB.APIKey, c.Torbox.APIKey, c.Redis.Username, c.Redis.Password} {
			if strings.Contains(string(data), secret) {
				t.Fatal("serialized config includes credentials")
			}
		}
	}

	t.Setenv("PORT", "8125")
	t.Setenv("REDIS_USERNAME", "")
	t.Setenv("REDIS_PASSWORD", "exported")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Server.Port != 8125 || c.Redis.Username != "" || c.Redis.Password != "exported" {
		t.Fatal("exported values should override .env, including an explicitly empty username")
	}
	t.Setenv("PORT", "")
	t.Setenv("TMDB_API_KEY", "")
	expectLoadError(t, "PORT", "TMDB_API_KEY")
}

func TestInvalidEnvironment(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"JACKETT_API_KEY", ""}, {"TMDB_API_KEY", " "}, {"TORBOX_API_KEY", ""},
		{"PORT", ""}, {"LOG_LEVEL", ""}, {"PORT", "bad"}, {"PORT", "0"}, {"PORT", "65536"}, {"LOG_LEVEL", "bad"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			setupConfig(t)
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("expected an error naming %s, got %v", tc.key, err)
			}
		})
	}
}

func TestMalformedDotenv(t *testing.T) {
	setupConfig(t)
	if err := os.WriteFile(".env", []byte("REDIS_PASSWORD='secret"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), ".env") || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected a .env error without the offending value")
	}
}
