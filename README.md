# subflux

[![Image Size](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/subflux/badges/size.json)](https://github.com/cplieger/subflux/pkgs/container/subflux) [![Platforms](https://img.shields.io/badge/platforms-amd64%20%7C%20arm64-blue)](https://github.com/cplieger/subflux/pkgs/container/subflux) [![base: Distroless](https://img.shields.io/badge/base-Distroless_nonroot-4285F4?logo=google)](https://github.com/cplieger/subflux/blob/main/Dockerfile) [![Mutation](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/subflux/badges/mutation.json)](https://github.com/cplieger/subflux/issues?q=label%3Agremlins-tracker) [![SBOM](https://img.shields.io/badge/SBOM-SPDX-1D4ED8)](https://github.com/cplieger/subflux/releases)

<!-- hub-overview BEGIN -->
subflux finds, downloads and times subtitles for the shows and movies your media sources list, and saves them next to each video. A media source is an app that manages your library; subflux supports Sonarr and Radarr. It reads the library only through them and does not scan folders on its own.

## ⚠️ Alpha software

subflux is under active development and has not reached version 1.0. Any update can change the config format, the saved state, the API or the behavior. Pin a specific image tag instead of `latest`, and read the release notes before you upgrade.

The `dev` branch is mid-rebuild. Its image serves a placeholder page on port 8374 and `/healthz`, `/readyz` and `/metrics` on port 8375. It reads your sources, and it searches for subtitles only when `search.enabled` is `true` in `config.yaml`. Run a released `main` tag.

## What it does

subflux gets subtitles in your languages onto your whole library:

- Checks each source every 30 seconds and fetches subtitles for each new download.
- Works through the videos you already had, 10 a day unless you change it, to fill gaps.
- Fixes each download's timing to match a subtitle track in the video, or optionally its audio.
- Shows coverage on a web page, where you can search, pick and re-time subtitles by hand.

## Who it is for

subflux is built for people who run Sonarr, Radarr or both on a Docker host and want subtitles without picking them by hand. It picks languages from each file's audio track and can fetch forced and hearing-impaired versions. A 52,000-episode library runs in 1 GB of memory.

You need a Sonarr or Radarr instance with its API key, and your media mounted writable at the paths they use. subflux searches fifteen subtitle sites:

| Site | What it finds | What it needs |
| --- | --- | --- |
| OpenSubtitles | Movie and TV subtitles | An account and an API key |
| Gestdown | TV subtitles from Addic7ed | No account |
| SubSource | Movie and TV subtitles | An API key |
| SubDL | Movie and TV subtitles | An API key |
| BetaSeries | English and French TV subtitles | An API key |
| AnimeTosho | Anime subtitles from the releases it indexes | No account |
| YIFY Subtitles | Movie subtitles | No account |
| HDBits | Subtitles of HDBits.org torrents | An account and its passkey |
| TsukiHime | Anime subtitles from the releases it indexes | No account |
| Jimaku | Japanese subtitles, mostly for Japanese drama and film | An API key |
| Subs.ro | Romanian subtitles, and some in eight other languages | An API key |
| Assrt | Chinese and English subtitles | An API token |
| SubX | Spanish subtitles from the Subdivx catalogue | An API key |
| TVsubtitles.net | TV subtitles | No account |
| MovieSubtitles.org | Movie subtitles | No account |

Every site but four is read through its official API or published feed. The exceptions are YIFY Subtitles, TVsubtitles.net and MovieSubtitles.org, which have no API, and SubX, which re-serves Subdivx, a site with no API. subflux reads all four sparingly: it honours each host's `robots.txt`, sends at most four requests per search or download, waits at least 10 seconds between automatic ones and pauses the whole site, searches, downloads and the connection test, for at least an hour after the site answers any of them with 403, 429 or 503.

Anime episode mapping comes from [animap](https://github.com/cplieger/animap), where you can report wrong or missing anime subtitles caused by a mapping.

Consider [Bazarr](https://github.com/morpheus65535/bazarr) if you want a native install on Windows, macOS or a Raspberry Pi, or a site such as Titlovi or Napiprojekt. It supports 184 subtitle languages and Whisper speech-to-text.

subflux is free software under the AGPL-3.0-or-later license.
<!-- hub-overview END -->

## Quick start

The image is on GitHub Container Registry and Docker Hub, for `amd64` and `arm64`. This is the [`compose.yaml`](compose.yaml) in this repository.

```yaml
services:
  subflux:
    image: ghcr.io/cplieger/subflux:latest
    container_name: subflux
    restart: unless-stopped
    # subflux finishes its shutdown within 8 seconds; this leaves it room before Docker kills it.
    stop_grace_period: 10s
    # Run "sudo install -d -o 1000 -g 1000 /opt/appdata/subflux" before the first start,
    # or the container restarts in a loop. If .env sets PUID and PGID, use those numbers.
    user: "${PUID:-1000}:${PGID:-1000}"

    ports:
      # The web page and the API, over HTTPS. Keep the same number on both sides: the
      # HTTP port's redirect names 8374.
      - "8374:8374"
      # Plain HTTP: redirects a browser to 8374, and serves a reverse proxy on this host
      # that server.trusted_proxies lists.
      - "8373:8373"
      # /healthz, /readyz and /metrics, for an uptime prober and Prometheus. They answer
      # the names in server.allowed_hosts, so list the name Prometheus scrapes them by.
      - "8375:8375"

    volumes:
      - "/opt/appdata/subflux:/config"  # settings and saved state
      # Put the path your sources show for your media on the right, writable by the user above.
      - "/path/to/media:/media"
```

1. Create the settings folder for user 1000 with `sudo install -d -o 1000 -g 1000 /opt/appdata/subflux`. If your `.env` sets `PUID` and `PGID`, use those numbers.
2. Replace `/path/to/media` with your media folder, and `/media` with the root folder your sources show (in Sonarr and Radarr, under Settings, then Media Management). If they use two root folders, add one line for each.
3. Run `docker compose up -d`.
4. Create the admin account with `docker exec subflux /subflux create-user <name> --role admin`, which prints a temporary password, valid for 24 hours and one sign-in, after which the admin sets a password of their own; `temporary-password <name>` prints a new one. If password sign-in is off in the settings subflux runs with, such as with `auth.password_login: false` in `config.yaml`, run `docker exec subflux /subflux enable-password-login` first. This build serves no sign-in or setup page: port 8374 answers a placeholder until the web interface returns.
5. Write your sources into `config.yaml`, each with its address as you open it from another device, not `localhost`, and the API key from the General page of its Settings. Add the right-hand paths from step 2 as media roots, then your subtitle sites and languages, as [Configuration](docs/configuration.md) lists.

Run `docker logs subflux`. You should see `HTTP server listening`.

Port 8374 serves HTTPS under a local root subflux creates in `/config/tls`, so a browser warns at `https://<host address>:8374`. Compare the fingerprint it shows with the `serving:` line of `docker exec subflux /subflux fingerprint` before you type anything, and back up `/config/tls/root.pem`, as [Security](docs/hardening.md#https-and-the-two-ports) explains.

When one root folder holds several shares mounted separately, such as `/media/tv` and `/media/anime` from two NAS shares, give the source one path mapping per share with the same path on both sides. Each share is then its own media root, so an unmounted share pauses only its own folder instead of looking empty. [Configuration](docs/configuration.md#sources) shows the mapping.

## Configuration reference

Every setting is in the web page's Settings dialog and is saved to `/config/config.yaml`. To write the file yourself, and for the settings that wait for a restart, see [Configuration](docs/configuration.md). A value in the file cannot hold a literal `${`, which always starts a `${SUBFLUX_...}` environment reference, and YAML anchors and aliases are refused. Do not edit the file while a settings save runs, since the save can overwrite an edit made meanwhile.

| Key | Default | Description |
| --- | --- | --- |
| `languages` | required | The subtitle languages to fetch. List at least one target in `default` or a rule |
| `scan.change_interval` | `30s` | How often subflux checks each source for imports, renames and deletes, from `10s` to `1h` |
| `scan.whole_interval` | `24h` | Time between the end of one full library scan and the start of the next, from `1h` to `720h` |
| `search.enabled` | `false` | Search the subtitle sites and save what they have beside your videos. While it is off, subflux only reads your library |
| `search.old_videos_per_day` | `10` | How many of the videos you already had are searched in a day, from 0 to 5000, spread evenly: at 10, one every 2 hours 24 minutes. The wait starts again when subflux restarts or its settings are saved. A video no site needs to be asked for does not count, and `0` searches new downloads only. A new download is searched at once, and again after a full scan for its first 30 days while a subtitle is missing, whatever this says |
| `search.upgrade_window_days` | `7` | For how many days after a download a better fitting subtitle replaces it, from 0 to 365. `0` turns these upgrades off |
| `post_processing.strip_tags` | `true` | Remove `<i>`, `<b>`, `<u>`, `<s>` and `<font>` tags. Any other tag, such as `<iframe>`, stays as text |
| `server.log_level` | `info` | `debug`, `info`, `warn` or `error` |
| `backup.enabled` | `false` | Write scheduled copies of the database |

Every other setting, the command line and environment references in `config.yaml` are in [Configuration](docs/configuration.md).

| Variable | Description | Default |
| --- | --- | --- |
| `PUID`, `PGID` | The user and group the container runs as, read by `compose.yaml` | `1000` |
| `OPS_LISTEN_ADDR` | The address `/healthz`, `/readyz` and `/metrics` listen on, such as `127.0.0.1:8375` to keep them inside the container. It cannot use port 8373 or 8374 | `:8375` |
| `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY` | The proxy subflux sends its outbound requests through, and the hosts that go direct, as [Configuration](docs/configuration.md#outbound-proxy) describes | _(unset: direct)_ |

| Mount | Description |
| --- | --- |
| `/config` | `config.yaml`, the `subflux.bolt` database, the TLS keys in `tls/` and the public trust bundle in `tls-public/` |
| `/media` | Your media, where subflux writes subtitle files next to each video |

| Port | Description |
| --- | --- |
| `8374` | The web page and the API, over HTTPS |
| `8373` | Plain HTTP: a redirect to port 8374, and a reverse proxy on the same host |
| `8375` | `/healthz`, `/readyz` and `/metrics`, for an uptime prober and Prometheus |

## Security

Create the admin account right after the first start, with `docker exec subflux /subflux create-user <name> --role admin`. Only processes inside the container reach that command, and this build serves no setup page. No password, cookie or key crosses plain HTTP. A [reverse proxy](https://github.com/cplieger/docs/blob/main/docs/reverse-proxy.md) in a container on subflux's host reaches `http://subflux:8373` from one fixed address listed in `server.trusted_proxies`. One on the host outside a container reaches `https://127.0.0.1:8374`, and one on another machine `https://<subflux host address>:8374`. Both trust `/config/tls-public/bundle.pem` and verify the TLS server name `subflux.internal`. A proxy that pointed at `http://subflux:8374` moves to one of these. List its public name in `server.allowed_hosts` unless a passkey origin or the OIDC redirect URL already names it. `/healthz`, `/readyz` and `/metrics` answer without a login. Port 8375 answers the names in `server.allowed_hosts` and a request from inside the container to `localhost` or a loopback address, so list the name Prometheus scrapes it by. To keep it private, set `OPS_LISTEN_ADDR` to `127.0.0.1:8375` or do not publish the port.

Logins use passwords, passkeys or OIDC, and an admin can create API keys for scripts. Saved site passwords and API keys are never sent back to the browser. Passkeys work only at the addresses `auth.passkey_origins` lists. Setting `auth.disable_auth` turns login off and treats every request as an admin.

The image has no shell and runs as the user in `compose.yaml`. subflux checks each subtitle site's address before it connects. [Security](docs/hardening.md) covers the first admin account, HTTPS, reverse proxies, passkeys, API key permissions, running subflux on the internet and what the image contains.

## Troubleshooting

The healthcheck runs `subflux health`, which asks `/healthz` on the ops port, 8375 unless `OPS_LISTEN_ADDR` moves it, and passes while subflux serves and its running settings did not fail to load. A settings file that does not load makes it fail: [Recovering settings](docs/configuration.md#recovering-settings) says how to fix it. Docker checks every 30 seconds after a 15-second start period and marks the container unhealthy after 3 failures in a row. A wrong API key or an unreachable source keeps it healthy. Docker's health state notifies nobody: to hear that subflux is down, load the alert rules below or point an uptime prober at `/healthz` on the ops port, as [Monitoring](docs/monitoring.md#knowing-the-app-is-alive) describes.

- An alert says subtitles cannot be written in a folder. subflux pauses work there and retries every 5 minutes. Make the folder writable for the container user.
- An alert says a media root is unavailable. The folder is missing, empty or cannot be opened. Mount it, or fix the root folder in the source's app or the source's `path_mappings`.
- An alert says a subtitle site was disabled. The site rejected your credentials three times. Save new ones or press the site's **Test** button.
- A share is unmounted. subflux keeps its records, shows an alert naming the media root by a short id and holds new imports there until the share returns.

[How subflux works](docs/how-it-works.md) explains each case in full.

## Monitoring

subflux serves Prometheus metrics at `/metrics` on port 8375 and writes JSON logs. Prometheus alert rules ship in [`alerts/promql.yaml`](alerts/promql.yaml). [Monitoring and alerts](docs/monitoring.md) lists the metrics and the rules and shows how to load them.

## Documentation

- [Configuration](docs/configuration.md) lists every setting and command, for anyone writing `config.yaml` by hand.
- [How subflux works](docs/how-it-works.md) covers fit classes, timing, credential handling and the limits.
- [Security](docs/hardening.md) covers the first admin account, HTTPS, reverse proxies, passkeys, API key permissions, running subflux on the internet and what the image contains.
- [Monitoring and alerts](docs/monitoring.md) lists the metrics, the alert rules and the condition codes each rule pages for.
- [Database maintenance](docs/database-maintenance.md) covers format resets, a database that cannot be opened and compaction.

## Credits

- [FFmpeg](https://ffmpeg.org/) and [x264](https://www.videolan.org/developers/x264.html) are built into the image to read subtitle and audio tracks and to stream the preview in the timing editor.
- The timing engine is a Go port of the alignment algorithm in [alass](https://github.com/kaegi/alass) by [@kaegi](https://github.com/kaegi).
- The audio timing uses a port of the voice-activity detector from the [WebRTC project](https://webrtc.org/), re-tuned for film audio.
- Chinese and English subtitle search is provided by [Assrt](https://assrt.net/).
- English and French TV subtitle search uses the [BetaSeries](https://www.betaseries.com/) API.

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md).

## Disclaimer

This project is built with care and follows security best practices, but it is intended for personal / self-hosted use. No guarantees of fitness for production environments. Use at your own risk.

This project was built with AI assistance. The human maintainer defines architecture, supervises implementation, and makes all final decisions.

## License

AGPL-3.0-or-later. See [LICENSE](LICENSE). The image carries the license text of every bundled component under `/usr/share/licenses/`.

The image bundles two upstream programs built from source, both GPL-2.0-or-later: [FFmpeg](https://ffmpeg.org/) (the `FFMPEG_VERSION` pin in the Dockerfile, fetched as the `n<version>` tag archive of <https://github.com/FFmpeg/FFmpeg>) and [x264](https://www.videolan.org/developers/x264.html) (the `X264_COMMIT` pin, cloned from <https://code.videolan.org/videolan/x264.git>). The build applies no patches; this repository's Dockerfile, together with those two pinned sources, is the complete build recipe, which is how the GPL source offer for the shipped binaries is met.

Three upstream projects are ported rather than bundled: into `internal/subsync`, the alignment algorithms of [alass](https://github.com/kaegi/alass) (GPL-3.0-or-later, which section 13 of the GPLv3 lets an AGPL-3.0 program contain) and the voice activity detector of [WebRTC](https://webrtc.googlesource.com/src/) (BSD-3-Clause); into `internal/subtitleenc/icu`, the charset detector of [ICU](https://github.com/unicode-org/icu) (Unicode-3.0). Their license texts, with the files that carry the ported and imported code, are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Release names are read by the `releasename/upstream` package of [arrapi](https://github.com/cplieger/arrapi), at the version `go.mod` pins: it is GPL-3.0-or-later, holds Sonarr's and Radarr's patterns (GPL-3.0) and TRaSH-Guides' custom formats (MIT), and its notices are in its own THIRD_PARTY_NOTICES.md.
