# Scrapper

Scrapper is a self-hosted Stremio add-on written in Go. It searches your Jackett indexers for movies and TV episodes, ranks matching releases, and plays the selected file through TorBox.

Scrapper can pick the requested episode from a season or series pack. In this [example](internal/stremio/format_test.go), Stremio shows the episode’s size of 295 MiB even though the full pack is 49 GiB.

```text
1080p Blu-ray · AV1 · 295 MiB
Black Clover S01E94 — BlackRabbit
MKV · Opus 2.0 · Dual audio
TorBox cached · 52BT · 1 seed
```

The example configuration shows only **TorBox cached** results. Searching leaves your TorBox account unchanged. Opening a stream adds or reuses the torrent and redirects the player to the selected file.

## Quick start

You’ll need Go 1.26 or later, Docker Compose, a TMDB API read access token, and a TorBox API key. This guide assumes Stremio and Scrapper run on the same machine.

> [!IMPORTANT]
> Scrapper listens on all network interfaces and shares one TorBox account across all clients. Keep the add-on and the ports published by Compose on a trusted network.

### 1. Start the supporting services

```sh
git clone https://github.com/agrippa1027/stremio-torrent-scrapper.git
cd stremio-torrent-scrapper
cp -n config.example.yml config.yml
cp -n .env.example .env
docker compose up -d
```

[Docker Compose](docker-compose.yml) starts Jackett, FlareSolverr, and Redis. You’ll start the Go add-on separately in step 3.

### 2. Configure Jackett and add your credentials

Open the [Jackett dashboard](http://localhost:9117), add at least one indexer, and test it. Fill in the three blank API settings in `.env`.

| Setting | Value |
| --- | --- |
| `JACKETT_API_KEY` | API key from the Jackett dashboard |
| `TMDB_API_KEY` | TMDB **API Read Access Token** used for bearer authentication |
| `TORBOX_API_KEY` | API key for the TorBox account you want to use for playback |

### 3. Run Scrapper and install it in Stremio

From the repository root, run the following command and leave it running.

```sh
go run ./cmd/addon
```

Open [the manifest](http://localhost:8080/manifest.json) in a browser. You should see JSON with the name `Scrapper`. Use the same URL to install the add-on in Stremio.

```text
http://localhost:8080/manifest.json
```

Open a movie or episode in your existing Stremio catalog to see matching streams.

If Stremio runs on another device, replace `localhost:8080` with an address it can reach. Behind a reverse proxy, preserve the external `Host` and set `X-Forwarded-Proto` to the external scheme. Scrapper uses both to build playback URLs.

## Configure search and playback

Scrapper reads `config.yml` and an optional `.env` from the working directory at startup. Restart it after editing either file. Exported environment variables take precedence over `.env`, even when empty.

The table shows common settings from [config.example.yml](config.example.yml). For example, to show only HD releases or better, set `minresolution: "720p"` under `filter` in `config.yml`.

| Setting | Example value | Effect |
| --- | --- | --- |
| `torbox.cachedonly` | `true` | Set to `false` to include **Add to TorBox** results. These may need time to download after selection. |
| `filter.maxresults` | `30` | Limits streams after filtering and TorBox checks. |
| `filter.minresolution` | `""` | Allows any resolution. Set a minimum of `480p`, `720p`, `1080p`, or `2160p`. |
| `filter.minseeders` | `0` | Excludes releases below the specified seed count. |
| `filter.allowseasonpacks` and `filter.allowseriespacks` | `true` for both | Disable both to skip the broader season search. |
| `filter.minperepisodemb` and `filter.maxperepisodemb` | `50` and `20000` | Set the allowed size range in MiB per episode. Movies are exempt. |
| `jackett.timeout` | `8` | Sets one deadline in seconds for indexer discovery and all parallel lookups. |

<details>
<summary>Startup validation and environment settings</summary>

Start with [config.example.yml](config.example.yml) and [.env.example](.env.example). Scrapper rejects unknown YAML keys, missing required values, and invalid settings before it starts listening.

- Set `PORT` in the environment or `.env` (the example uses `8080`), or set `server.port` in YAML. `PORT` takes precedence.
- Set `LOG_LEVEL` to `debug`, `info`, `warn`, `error`, or `fatal`.
- The manifest requires `id`, `name`, `version`, `resources` including `stream`, `types` containing `movie`, `series`, or both, and `catalogs` (use `[]` for none). The description and logo are optional.
- Set an absolute `baseurl` and a positive `timeout` in seconds for each of Jackett, TMDB, and TorBox. Keep `torbox.cachedonly` and all `filter` fields, including `trashqualities`. Write `false`, `0`, and `""` explicitly where applicable.

</details>

<details>
<summary>How Scrapper ranks releases and picks an episode</summary>

1. TMDB resolves the IMDb ID to a title. Scrapper caches Jackett’s indexer list for one minute and searches each configured indexer in parallel. With packs enabled, it looks up both the episode and the season.
2. Scrapper checks the info hash or magnet, size, seed count, and category. It excludes archives and samples, then applies the title, quality, resolution, episode, and pack filters. For each normalized hash, it keeps the valid copy with the most seeders.
3. For episode ranges, Scrapper divides the release size by the number of parsed episodes. For other packs it uses the file count, capped at 60, or `filter.defaultepisodecount` per season when the file count is missing.
4. Resolution, source, codec, HDR, proper or repack tags, seeders, and freeleech affect ranking. An explicit episode match adds 50 points and a season pack adds 25. Scrapper checks TorBox in rank order, up to 100 hashes per batch, until it fills the result limit or runs out of candidates.
5. When TorBox lists files, Scrapper skips samples and extras and picks the largest matching video. Explicit season and episode markers take priority. For season one, a pack can match a unique file such as `Black Clover - 094.mkv` if another numbered video shares the normalized title. A single-episode release can use a lone unnumbered video.

When the episode size is unknown, the stream description labels the pack and shows its total size. Media and language details come from release and file names.

If TorBox supplies a matching file ID during search, Scrapper uses it to request the download link directly at playback. Otherwise, it fetches the torrent details and selects the file then.

</details>

<details>
<summary>Optional Redis caching</summary>

Remove the entire `redis` section to disable Redis caching. To enable it, specify `host`, `port`, and `db` (including `db: 0` for database zero). If authentication is required, set `REDIS_PASSWORD` and optionally `REDIS_USERNAME` in the environment or `.env`.

| Cached data | Lifetime | Example key |
| --- | --- | --- |
| TMDB title | 24 hours | `tt0133093` |
| Jackett movie results | 30 minutes per indexer | `jackett:tt0133093` |
| Jackett season results shared across episodes | 30 minutes per indexer | `jackett:tt0386676:5` |
| Jackett episode results | 30 minutes per indexer | `jackett:tt0386676:5:16` |
| TorBox torrent ID | 24 hours | `torbox:<account_fingerprint>:<info_hash>` |

Jackett caching requires Redis 8 or later for [HSETEX](https://redis.io/docs/latest/commands/hsetex/). Use one Jackett instance per Redis database. Only successful, nonempty results are cached. To check the remaining lifetime in seconds, run `HTTL jackett:tt0386676:5:16 FIELDS 1 <indexer_id>` in the Redis CLI.

Scrapper checks TorBox availability even on a Jackett cache hit. Episodes in the same pack reuse a torrent ID and get separate file links. If TorBox reports that the torrent has left the account, Scrapper refreshes the ID once. If Redis is unavailable, Scrapper queries the upstream services directly.

</details>

## Troubleshooting

To test search without starting playback, run either request in a second terminal. Series IDs use the format `IMDb ID:season:episode`.

```sh
curl -fsS http://localhost:8080/stream/movie/tt0133093.json
curl -fsS http://localhost:8080/stream/series/tt0386676:5:16.json
```

| Symptom | What to check |
| --- | --- |
| `{"streams":[]}` | TMDB may have no title, or no release passed the filters and TorBox checks. Test the title in Jackett, then inspect the debug logs below. |
| Some indexers are missing | Scrapper keeps results from other indexers when one times out. Two consecutive failures pause live lookups for that indexer for two minutes. Episode and season requests count separately. Cached results remain available. |
| Playback returns `404` | Search again. Scrapper keeps up to 4,096 playback links in memory for six hours, and a restart clears them. A fresh link can also return `404` if no video matches. |
| Playback returns `503` with `Retry-After: 30` | TorBox is still downloading the torrent. Retry after 30 seconds. |
| Search or playback returns `502` | Check the add-on logs for the failing service, then verify its URL and credentials. |

<details>
<summary>Trace a search with LOG_LEVEL=debug</summary>

Set `LOG_LEVEL=debug`, restart Scrapper, and repeat the search. Follow the lines with the same IMDb ID, season, and episode.

| Log message | What to look for |
| --- | --- |
| `Jackett results merged` | `lookups` includes failures and requests that missed the deadline (`skipped_deadline`). Season searches can also return individual episodes. |
| `filtered Jackett results` | Each rejected row has one reason, the first check it failed. A duplicate counts once even if it replaces an earlier row. |
| `TorBox cache batch checked` | Compare `cached` with `accepted`. A cached pack may lack the requested episode. |
| `stream selection` | Compare `uncached_rejected`, `no_matching_video`, and `skipped_after_limit`. The `file_check_deferred` count covers returned streams that need file selection at playback. |
| `search finished` | Final stream count and total search time. |

In this example, 24 of 117 results passed the filters. TorBox had 13 cached releases, five of which lacked a matching video. Stremio received eight streams.

```text
filtered Jackett results results=117 candidates=24 rejected=93 invalid_hash=42 title_mismatch=2 wrong_category=25 wrong_episode=24
TorBox cache batch checked checked=24 cached=13 accepted=8
stream selection candidates=24 cached_only=true uncached_rejected=11 no_matching_video=5 limit=30 skipped_after_limit=0 streams=8 file_check_deferred=0
```

</details>

## Development

The default tests use in-process fixtures and require no live services or API keys.

```sh
go build ./...
go vet ./...
go test -race ./...
```

To run the optional live TMDB test, set `TMDB_API_KEY` and run `go test -tags integration -count=1 ./internal/tmdb`.

## Roadmap

- Integrate Trakt.
- Extend the project into a standalone Stremio replacement.
