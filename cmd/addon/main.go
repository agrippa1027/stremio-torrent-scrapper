package main

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"charm.land/log/v2"
	"github.com/redis/go-redis/v9"

	"scrapper/config"
	"scrapper/internal/cache"
	"scrapper/internal/jackett"
	"scrapper/internal/stream"
	"scrapper/internal/stremio"
	"scrapper/internal/tmdb"
	"scrapper/internal/torbox"
	"scrapper/logging"
)

func main() {
	if err := run(); err != nil {
		log.Fatal("addon", "error", err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("cannot start addon with invalid configuration: %w", err)
	}

	logger := logging.Logger(cfg.Server.LogLevel)

	var store cache.Store
	if cfg.Redis.Host != "" {
		client := redis.NewClient(&redis.Options{
			Addr:                  net.JoinHostPort(cfg.Redis.Host, strconv.Itoa(cfg.Redis.Port)),
			DB:                    cfg.Redis.DB,
			Username:              cfg.Redis.Username,
			Password:              cfg.Redis.Password,
			DialTimeout:           time.Second,
			ReadTimeout:           time.Second,
			WriteTimeout:          time.Second,
			MaxRetries:            -1,
			ContextTimeoutEnabled: true,
		})
		defer client.Close()
		store = client
	}

	handler, err := newHandler(cfg, &http.Client{}, store, logger)
	if err != nil {
		return err
	}

	// Keep the overall request deadline inside the server write timeout, even
	// when a search needs several cache batches.
	const requestTimeout = 85 * time.Second
	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Server.Port),
		Handler:           http.TimeoutHandler(handler, requestTimeout, "upstream timeout"),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      requestTimeout + 5*time.Second,
		IdleTimeout:       60 * time.Second,
	}
	logger.Info("listening", "address", srv.Addr)

	return srv.ListenAndServe()
}

func newHandler(cfg config.Config, httpClient *http.Client, store cache.Store, logger *log.Logger) (http.Handler, error) {
	titles, err := tmdb.New(tmdb.Options{
		APIKey:         cfg.TMDB.APIKey,
		BaseURL:        cfg.TMDB.BaseURL,
		TimeoutSeconds: cfg.TMDB.TimeoutSeconds,
	}, httpClient, store, logger)
	if err != nil {
		return nil, err
	}

	indexer, err := jackett.New(jackett.Options{
		BaseURL: cfg.Jackett.BaseURL,
		APIKey:  cfg.Jackett.APIKey,
		Timeout: cfg.Jackett.Timeout,
		Cache:   store,
	}, httpClient)
	if err != nil {
		return nil, err
	}

	player, err := torbox.New(torbox.Options{
		BaseURL: cfg.Torbox.BaseURL,
		APIKey:  cfg.Torbox.APIKey,
		Timeout: cfg.Torbox.Timeout,
		Cache:   store,
	}, httpClient)
	if err != nil {
		return nil, err
	}

	service := stream.New(titles, indexer, player, cfg.Filter, cfg.Torbox.CachedOnly)
	app := stremio.New(cfg.Manifest, service, logger)

	return app.Handler(), nil
}
