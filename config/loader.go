package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"charm.land/log/v2"
	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

// Load reads config.yml and the optional .env in the working directory.
// Exported variables take precedence without changing the process environment.
func Load() (Config, error) {
	data, err := os.ReadFile("config.yml")
	if err != nil {
		return Config{}, err
	}

	// A typed decode alone cannot distinguish an omitted key from an explicit
	// false, 0 or "". Keep that distinction at the configuration boundary.
	var fields map[string]map[string]any
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	err = decoder.Decode(&fields)
	if errors.Is(err, io.EOF) {
		return Config{}, errors.New("config.yml is empty")
	}
	if err != nil {
		return Config{}, fmt.Errorf("parse config.yml: %w", err)
	}
	if err := decoder.Decode(new(yaml.Node)); err != io.EOF {
		return Config{}, errors.New("config.yml must contain a single YAML document")
	}

	// The strict decoder still populates valid fields when a key is unknown.
	// Report those errors together with missing settings in the same run.
	var cfg Config
	decoder = yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	decodeErr := decoder.Decode(&cfg)
	if decodeErr != nil {
		decodeErr = fmt.Errorf("parse config.yml: %w", decodeErr)
	}

	yamlErr := cfg.validate(fields)
	envErr := cfg.loadEnv()

	if err := errors.Join(decodeErr, yamlErr, envErr); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func readDotEnv() (map[string]string, error) {
	file, err := godotenv.Read(".env")
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if pathErr, ok := errors.AsType[*os.PathError](err); ok {
		return nil, pathErr
	}
	// The dotenv parser includes the offending line, which may contain a secret.
	return nil, errors.New("invalid .env syntax")
}

func (cfg *Config) loadEnv() error {
	file, err := readDotEnv()
	if err != nil {
		return err
	}

	lookup := func(key string) (string, bool) {
		if value, ok := os.LookupEnv(key); ok {
			return value, true
		}
		value, ok := file[key]
		return value, ok
	}

	var errs []error
	required := func(key string) string {
		value, _ := lookup(key)
		value = strings.TrimSpace(value)
		if value == "" {
			errs = append(errs, fmt.Errorf("%s is required", key))
		}
		return value
	}

	cfg.Jackett.APIKey = required("JACKETT_API_KEY")
	cfg.TMDB.APIKey = required("TMDB_API_KEY")
	cfg.Torbox.APIKey = required("TORBOX_API_KEY")
	cfg.Redis.Username, _ = lookup("REDIS_USERNAME")
	cfg.Redis.Password, _ = lookup("REDIS_PASSWORD")

	if err := cfg.Server.loadPort(lookup("PORT")); err != nil {
		errs = append(errs, err)
	}

	level := required("LOG_LEVEL")
	if level == "" {
		return errors.Join(errs...)
	}
	cfg.Server.LogLevel, err = log.ParseLevel(level)
	if err != nil {
		errs = append(errs, errors.New("LOG_LEVEL must be debug, info, warn, error or fatal"))
	}
	return errors.Join(errs...)
}

func (s *ServerConfig) loadPort(value string, provided bool) error {
	if !provided && s.Port == 0 {
		return errors.New("PORT or server.port is required")
	}
	if !provided {
		return nil
	}
	port, err := strconv.Atoi(value)
	if err != nil || !validPort(port) {
		return errors.New("PORT must be an integer between 1 and 65535")
	}
	s.Port = port
	return nil
}
