# Scrapper

Scrapper is a Go Stremio addon for movies and series. It resolves IMDb IDs with TMDB, searches configured Jackett indexers, and checks which releases TorBox can play.

## Run locally

Use Go 1.26 or newer. For a fresh checkout, run these commands from the repository root.

```sh
cp -n config.example.yml config.yml
cp -n .env.example .env
docker compose up -d
```

1. Configure indexers in [Jackett](http://localhost:9117) and put its API key in `JACKETT_API_KEY`.
2. Set `TMDB_API_KEY` to your TMDB API **read access token** and `TORBOX_API_KEY` to your TorBox key.
3. Run `go run ./cmd/addon`. Install the addon in Stremio using `http://localhost:8080/manifest.json` on the same machine.

The addon listens on all interfaces and uses one TorBox account. Keep it on a trusted network. When using a reverse proxy, preserve the request host and set `X-Forwarded-Proto` to the external scheme.

## Configuration

At startup the addon reads `config.yml` and an optional `.env` from the working directory. Missing required settings, unknown YAML keys and invalid values stop startup before the server listens. Use [config.example.yml](config.example.yml) and [.env.example](.env.example) as templates.

- Set `JACKETT_API_KEY`, `TMDB_API_KEY`, `TORBOX_API_KEY` and `LOG_LEVEL` in the environment or `.env`. Log levels are `debug`, `info`, `warn`, `error` and `fatal`. Exported variables take precedence, even when empty.
- Specify the listening port with `PORT` or `server.port` in YAML. `PORT` takes precedence.
- Provide the manifest ID, name, version, resources, types and catalogs. Use `manifest.types` (plural) with `movie`, `series` or both. Use `catalogs: []` for no catalogs. The description and logo are optional.
- Set a `baseurl` and a positive `timeout` in seconds for each of Jackett, TMDB and TorBox. Specify `torbox.cachedonly` and every `filter` setting, including `trashqualities`. Write `false`, `0` or `""` explicitly where applicable.
- Omit the entire `redis` section to disable caching of TMDB titles, Jackett results and TorBox torrent IDs. If enabled, specify `host`, `port` and `db`, including `db: 0` for database zero. Keep credentials in `REDIS_USERNAME` and `REDIS_PASSWORD` in the environment or `.env`. Leave the username blank for password-only authentication.

## Search and playback

```sh
curl http://localhost:8080/manifest.json
curl http://localhost:8080/stream/movie/tt0133093.json
curl http://localhost:8080/stream/series/tt0386676:05:16.json
```

The addon discovers configured indexers from Jackett once a minute and queries them individually in parallel. `jackett.timeout` sets one deadline for discovery and all Jackett lookups, including season packs. The example uses 8 seconds. When a source times out, the addon keeps results from the others. TMDB and TorBox have separate timeouts.

After two consecutive failed lookups, the addon skips live requests to that indexer for two minutes. Episode and season lookups count separately. Cached results remain available during the pause. Set `LOG_LEVEL=debug` to see each indexer's timing and outcome.

Redis stores TMDB titles for 24 hours. The Jackett cache uses one Redis hash per lookup and assumes a single Jackett instance per Redis database. Each indexer's successful, nonempty results expire independently after 30 minutes. This uses [HSETEX](https://redis.io/docs/latest/commands/hsetex/) on Redis 8 or newer. If Redis is unavailable, searches go directly to the upstream services.

| Lookup | Example Redis key |
| --- | --- |
| Movie | `jackett:tt0133093` |
| Season shared across episodes | `jackett:tt0386676:5` |
| Episode | `jackett:tt0386676:5:16` |

Use `HTTL jackett:tt0386676:5:16 FIELDS 1 <indexer_id>` to check an indexer's remaining lifetime in seconds.

Each search checks titles, categories, release quality, episode markers and sizes. It deduplicates by info hash, ranks releases, and checks TorBox availability in batches, even when Jackett results come from Redis. The result limit applies after availability checks. A successful search without matches returns `{"streams":[]}`.

Set `torbox.cachedonly` to `true` to show only cached results or `false` to include uncached results marked `[add]`. Opening a playback URL creates or reuses the selected torrent in your account. If search found a matching TorBox file ID, playback requests the download link directly with that ID. Otherwise, playback fetches the torrent details and selects the file. This lookup returns HTTP 503 with a retry delay for an unfinished download or HTTP 404 for a missing episode.

Redis stores the TorBox torrent ID for 24 hours under `torbox:<account_fingerprint>:<info_hash>`. Episodes in the same pack reuse that ID and request separate links for their own files. If TorBox reports that the torrent is missing from the account, playback refreshes the ID once.

Playback links point back to the addon. The process keeps up to 4,096 links for six hours. Repeat the search after a restart or if a link expires.

Per-episode size limits use MiB and apply to series. When a pack has no file count, the filter estimates its size per episode using `filter.defaultepisodecount`. Accepted minimum resolutions are `480p`, `720p`, `1080p`, `2160p`, and an empty string for no minimum.

## Verify

```sh
go build ./...
go vet ./...
go test -race ./...
```

The default tests use in-process fixtures. To run the optional live TMDB test with your token, use `go test -tags integration -count=1 ./internal/tmdb`.

## Roadmap

- Integrate Trakt.
- Extend the project into a standalone Stremio replacement.
