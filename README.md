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

### Reading a search at debug level

Set `LOG_LEVEL=debug` and restart the addon. Follow the lines with the same IMDb ID, season and episode. For example, run `curl -s http://localhost:8080/stream/series/tt7441658:1:94.json | jq '.streams | length'` and look for these summaries in the addon terminal.

| Log message | How to read it |
| --- | --- |
| `Jackett results merged` | `lookups` includes failures and requests that never started before the deadline (`skipped_deadline`). For series, `episode_results` and `season_results` add up to the raw row count. A season search also returns individual episodes. |
| `filtered Jackett results` | `results = candidates + rejected`. Each rejected row has one reason, the first failed check. Only nonzero reasons appear. A duplicate counts once even if a better copy replaces an earlier row. |
| `TorBox cache batch checked` | Up to 100 hashes are checked at a time. `cached` counts cache hits. `accepted` counts streams kept from that batch. |
| `stream selection` | `candidates = uncached_rejected + no_matching_video + skipped_after_limit + streams`. The subset `file_check_deferred` had no file list and needs file selection at playback. |
| `search finished` | Final stream count and total request time. |

For example, a replay of 117 rows for Black Clover S01E94 produced the following counts. Live counts depend on which indexers respond before the deadline and what TorBox has cached.

```text
filtered Jackett results results=117 candidates=24 rejected=93 invalid_hash=42 title_mismatch=2 wrong_category=25 wrong_episode=24
TorBox cache batch checked checked=24 cached=13 accepted=8
stream selection candidates=24 cached_only=true uncached_rejected=11 no_matching_video=5 limit=30 skipped_after_limit=0 streams=8 file_check_deferred=0
```

### How streams qualify

1. Jackett searches by title. When packs are enabled, the broader season lookup finds releases that omit episode numbers. The addon needs a usable info hash from Jackett or a magnet to check TorBox. It skips missing sizes, insufficient seeders, disallowed categories, archives and samples.
2. The release parser checks the title, minimum resolution, blocked quality tags, requested episode or permitted packs, and per-episode size. The highest-seeded valid copy of each normalized hash survives. Different packs can contain the same episode.
3. Resolution, source, codec, HDR, proper or repack tags, seeders and freeleech contribute to a score. An explicit episode match gets 50 extra points and a season pack gets 25. The score determines check order. Only streams that pass the availability checks count toward `filter.maxresults`.
4. TorBox availability is checked even on a Jackett cache hit. If TorBox lists files, the addon excludes samples and extras and picks the largest matching video. Explicit season and episode markers take priority. For season one only, a pack can also match a unique file like `Black Clover - 094.mkv` if another numbered video has the same normalized show title. A single-episode release with just one unnumbered video can use that file. No matches returns `{"streams":[]}`.

Per-episode limits use MiB and apply to series. An explicit episode range uses the number of parsed episodes. Other packs use the reported file count capped at 60 or, if unavailable, `filter.defaultepisodecount` per season. Accepted minimum resolutions are `480p`, `720p`, `1080p`, `2160p`, and an empty string for no minimum.

### Stremio and playback

Stream rows use plain text. The heading shows the resolution, source, codec and size when available. For packs, the heading uses the selected video's size. If that size is unknown, the description identifies the pack and its total size instead. The remaining lines show the title, episode or year, release group, media details and languages. The final line shows TorBox availability, the indexer and its reported seed count. Technical and language details come from release and file names.

Set `torbox.cachedonly` to `true` to show only cached results or `false` to include uncached results marked `Add to TorBox`. Opening a playback URL creates or reuses the selected torrent in your account. If search found a matching TorBox file ID, playback requests the download link directly with that ID. Otherwise, playback fetches the torrent details and selects the file. This lookup returns HTTP 503 with a retry delay for an unfinished download or HTTP 404 for a missing episode.

Redis stores the TorBox torrent ID for 24 hours under `torbox:<account_fingerprint>:<info_hash>`. Episodes in the same pack reuse that ID and request separate links for their own files. If TorBox reports that the torrent is missing from the account, playback refreshes the ID once.

Playback links point back to the addon. The process keeps up to 4,096 links for six hours. Repeat the search after a restart or if a link expires.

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
