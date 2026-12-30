# subflux

[![Image Size](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/subflux/badges/size.json)](https://github.com/cplieger/subflux/pkgs/container/subflux) [![Platforms](https://img.shields.io/badge/platforms-amd64%20%7C%20arm64-blue)](https://github.com/cplieger/subflux/pkgs/container/subflux) [![base: Distroless](https://img.shields.io/badge/base-Distroless_nonroot-4285F4?logo=google)](https://github.com/cplieger/subflux/blob/main/Dockerfile) [![Mutation](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/subflux/badges/mutation.json)](https://github.com/cplieger/subflux/issues?q=label%3Agremlins-tracker) [![SBOM](https://img.shields.io/badge/SBOM-SPDX-1D4ED8)](https://github.com/cplieger/subflux/releases)

This README may describe changes that are not released yet. For the newest stable release, follow the [README on the `main` branch](https://github.com/cplieger/subflux/blob/main/README.md).

<!-- hub-overview BEGIN -->
subflux finds, downloads and times subtitles for the shows and movies in Sonarr and Radarr, and saves them next to each video. It reads your library only through those two.

## ⚠️ Alpha software

subflux is under active development and has not reached version 1.0. Any update can change the settings, the saved state, the API or the behavior. Read the [release notes](https://github.com/cplieger/subflux/releases) before you update.

The version described here is the `dev` image, and it has no web page yet. You set it up with commands, and then it does the work below. The web page returns later.

## What it does

subflux gets subtitles in your languages onto your whole library:

- Checks Sonarr and Radarr every 30 seconds and fetches subtitles for each new download.
- Scans the library once a day to fill gaps and upgrade recent subtitles.
- Fixes each download's timing to match a subtitle track in the video, or optionally its audio.
- Lets you see what is missing, and search, pick and re-time subtitles by hand, through its API for now.

## Who it is for

subflux is built for people who run Sonarr, Radarr or both on a Docker host and want subtitles without picking them by hand. It picks languages from each file's audio track and can fetch forced and hearing-impaired versions. A 52,000-episode library runs in 1 GB of memory.

You need a Sonarr or Radarr instance with its API key, and your media mounted writable at the paths they use.

subflux searches fifteen subtitle sites. Gestdown, AnimeTosho, TsukiHime, YIFY Subtitles, TVsubtitles.net and MovieSubtitles.org need no account. OpenSubtitles, SubSource, SubDL, BetaSeries, HDBits, Jimaku, Subs.ro, Assrt and SubX ask for one or for an API key. [Subtitle sites](docs/configuration.md#subtitle-sites) says what each one has.

Consider [Bazarr](https://github.com/morpheus65535/bazarr) if you want a native install on Windows, macOS or a Raspberry Pi, a site such as Titlovi, or Whisper speech-to-text.

subflux is free software under the AGPL-3.0-or-later license.
<!-- hub-overview END -->

## Quick start

The image is on GitHub Container Registry and Docker Hub, for `amd64` and `arm64`. This is the [`compose.yaml`](compose.yaml) in this repository.

```yaml
services:
  subflux:
    image: ghcr.io/cplieger/subflux:dev
    container_name: subflux
    restart: unless-stopped
    # subflux finishes its shutdown within 8 seconds; this leaves it room before Docker kills it.
    stop_grace_period: 10s
    # Run "sudo install -d -o 1000 -g 1000 /opt/appdata/subflux" before the first start, on
    # a local disk, or the container restarts in a loop. If .env sets PUID and PGID, use those.
    user: "${PUID:-1000}:${PGID:-1000}"

    # Where the commands of "docker exec subflux /subflux ..." reach the running subflux.
    tmpfs:
      - "/run/subflux:size=1m,mode=0700,uid=${PUID:-1000},gid=${PGID:-1000}"

    ports:
      # The API over HTTPS. Keep the same number on both sides: the HTTP port's
      # redirect names 8374.
      - "8374:8374"
      # Plain HTTP: redirects a browser to 8374, and serves a reverse proxy on this host
      # that you have listed as trusted.
      - "8373:8373"
      # /healthz, /readyz and /metrics, for an uptime prober and Prometheus. They answer
      # an IP address, and a name only once you have listed it (docs/hardening.md).
      - "8375:8375"

    volumes:
      - "/opt/appdata/subflux:/data"  # settings and saved state
      # Put the path your sources show for your media on the right, writable by the user above.
      # A path below /data, such as /data/media, works too.
      - "/path/to/media:/media"
```

1. Create the settings folder for user 1000 on a local disk, not on a network share, with `sudo install -d -o 1000 -g 1000 /opt/appdata/subflux`. If your `.env` sets `PUID` and `PGID`, use those numbers.
2. Replace `/path/to/media` with your media folder, and `/media` with the root folder your sources show (in Sonarr and Radarr, under Settings, then Media Management). If they use two root folders, add one line for each.
3. Run `docker compose up -d`.
4. Run `docker logs subflux`. You should see `HTTP server listening`.
5. Follow [Set up subflux with commands](docs/setup.md). It creates your account, chooses your languages, and connects Sonarr or Radarr and the subtitle sites.

If the container restarts in a loop, `docker logs subflux` says why. Mostly the settings folder belongs to another user than the one of step 1, or lies on a network share.

Port 8374 serves HTTPS under a certificate that subflux makes itself, so a browser warns at `https://<host address>:8374`. [Security](docs/https.md#the-local-root-and-the-serving-certificate) shows how to check it before you type anything, and which file in `/data/tls` to back up.

When one root folder holds several shares that are mounted separately, such as `/media/tv` and `/media/anime`, give the source one path mapping for each. An unmounted share then pauses only its own folder. [Media folders](docs/configuration.md#media-folders) shows how.

## Configuration reference

subflux keeps its settings in its database and reads no settings file. You change them through the API, and a change needs no restart. It does no work before you have set three things, a language, a media source and a subtitle site. Everything else has a default. [Configuration](docs/configuration.md) lists it all, with the command line.

| Variable | Description | Default |
| --- | --- | --- |
| `PUID`, `PGID` | The user and group the container runs as, read by `compose.yaml` | `1000` |
| `DATA_DIR` | The folder inside the container for everything subflux keeps, as a whole path. Mount your folder at the same path | `/data` |
| `OPS_LISTEN_ADDR` | The address `/healthz`, `/readyz` and `/metrics` listen on, such as `127.0.0.1:8375` to keep them inside the container. It cannot use port 8373 or 8374 | `:8375` |
| `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY` | The proxy subflux sends its outbound requests through, and the hosts that go direct, as [Configuration](docs/configuration.md#outbound-proxy) describes | _(unset: direct)_ |

| Mount | Description |
| --- | --- |
| `/data` | The databases in `sqlite-live/`, their backups in `backups/`, the key that encrypts stored passwords in `keys/`, the TLS keys in `tls/` and the public trust bundle in `tls-public/`. It has to be on a local disk. Let your backup tool copy `backups/` and leave out `sqlite-live/` |
| `/media` | Your media, where subflux writes subtitle files next to each video. If Sonarr and Radarr show it below `/data`, such as `/data/media`, mount it at that path: it fits beside what subflux keeps |

| Port | Description |
| --- | --- |
| `8374` | The API, over HTTPS |
| `8373` | Plain HTTP: a redirect to port 8374, and a reverse proxy on the same host |
| `8375` | `/healthz`, `/readyz` and `/metrics`, for an uptime prober and Prometheus |

## Security

Everybody signs in, and no setting turns that off. The first account needs a code that only the server prints, unless the browser is on your own network. subflux takes no password, cookie or key over plain HTTP, except from a reverse proxy on the same host that you have listed as trusted. The API never sends a stored one back.

Keep subflux on your own network. If you want to reach it from outside, let the internet reach none of its ports and put a [reverse proxy](https://github.com/cplieger/docs/blob/main/docs/reverse-proxy.md) with HTTPS in front, as [Running behind a reverse proxy](docs/https.md#running-behind-a-reverse-proxy) says. subflux answers at every IP address of its host, and at a host name only once you have listed it.

`/healthz`, `/readyz` and `/metrics` on port 8375 answer without a sign-in. To keep them private, set `OPS_LISTEN_ADDR` to `127.0.0.1:8375` or do not publish the port.

An API key can do only what you name when you make it. Give the right `connections` only to somebody you would trust with Sonarr itself, since it can send the stored keys to another address.

The image has no shell and runs as the user in `compose.yaml`. subflux checks each subtitle site's address before it connects. [Security](docs/hardening.md) covers accounts, single sign-on and the rights of an API key.

## Troubleshooting

The healthcheck runs `subflux health`, which asks `/healthz` on the ops port, 8375 unless `OPS_LISTEN_ADDR` moves it, and passes while subflux serves. Docker checks every 30 seconds after a 15-second start period and marks the container unhealthy after 3 failures in a row. A wrong API key or an unreachable source keeps it healthy. Docker tells nobody about it. To hear that subflux is down, load the alert rules below or point an uptime prober at `/healthz` on the ops port, as [Monitoring](docs/monitoring.md#knowing-the-app-is-alive) describes.

- An alert says subtitles cannot be written in a folder. subflux pauses work there and retries every 5 minutes. Make the folder writable for the container user.
- An alert says a media root is unavailable. The folder is missing, empty or cannot be opened. Mount it, or correct the root folder in Sonarr or Radarr or the `path_mappings` of the source.
- An alert says a subtitle site was disabled. The site rejected your credentials three times. Save new ones, or test the site as [Subtitle sites](docs/configuration.md#subtitle-sites) shows.
- The page says that subflux cannot open its database. It names the reason, and [Database maintenance](docs/database-maintenance.md#when-a-database-cannot-be-opened) says what to do about each one.
- A share is unmounted. subflux keeps its records, shows an alert naming the media root by a short id and holds new imports there until the share returns.

[How subflux works](docs/how-it-works.md) explains each case in full.

## Monitoring

subflux serves Prometheus metrics at `/metrics` on port 8375 and writes JSON logs. Prometheus alert rules ship in [`alerts/promql.yaml`](alerts/promql.yaml). [Monitoring and alerts](docs/monitoring.md) lists the metrics and the rules and shows how to load them.

## Documentation

- [Set up subflux with commands](docs/setup.md) takes a new subflux to its first subtitles.
- [Configuration](docs/configuration.md) lists every setting, variable and command.
- [How subflux works](docs/how-it-works.md) covers fit classes, timing, credential handling and the limits.
- [Security](docs/hardening.md) covers accounts, single sign-on, the rights of an API key and what the image contains.
- [HTTPS and reverse proxies](docs/https.md) covers the certificate, and reaching subflux by a name of your own.
- [Monitoring and alerts](docs/monitoring.md) lists the metrics, the alert rules and the condition codes each rule pages for.
- [Database maintenance](docs/database-maintenance.md) covers the files subflux keeps, their backups, and what to do when one cannot be opened.
- [API reference](docs/api-reference.gen.md) lists the calls, for anyone writing a script. Those for signing in, people and API keys are in [`docs/openapi.json`](docs/openapi.json).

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

Three upstream projects are ported rather than bundled: into `internal/subsync`, the alignment algorithms of [alass](https://github.com/kaegi/alass) (GPL-3.0-or-later, which section 13 of the GPLv3 lets an AGPL-3.0 program contain) and the voice activity detector of [WebRTC](https://webrtc.googlesource.com/src/) (BSD-3-Clause); into `internal/subtitleenc/icu`, the charset detector of [ICU](https://github.com/unicode-org/icu) (Unicode-3.0). Their license texts, with the files that carry the ported and imported code, are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Release names are read by the `upstream` package of [releasename](https://github.com/cplieger/releasename), at the version `go.mod` pins: it is GPL-3.0-or-later, holds Sonarr's and Radarr's patterns (GPL-3.0) and TRaSH-Guides' custom formats (MIT), and its notices are in its own THIRD_PARTY_NOTICES.md.
