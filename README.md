# subflux

[![Image Size](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/subflux/badges/size.json)](https://github.com/cplieger/subflux/pkgs/container/subflux) [![Platforms](https://img.shields.io/badge/platforms-amd64%20%7C%20arm64-blue)](https://github.com/cplieger/subflux/pkgs/container/subflux) [![base: Distroless](https://img.shields.io/badge/base-Distroless_nonroot-4285F4?logo=google)](https://github.com/cplieger/subflux/blob/main/Dockerfile) [![Mutation](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/subflux/badges/mutation.json)](https://github.com/cplieger/subflux/issues?q=label%3Agremlins-tracker) [![SBOM](https://img.shields.io/badge/SBOM-SPDX-1D4ED8)](https://github.com/cplieger/subflux/releases)

<!-- hub-overview BEGIN -->
subflux finds the subtitles that are missing beside your films and series, times them to the video and saves them next to it. It learns from Radarr and Sonarr what you have, and it never touches a subtitle file that somebody else put there.

## ⚠️ Being rebuilt

This branch holds a new subflux, written again from the ground up. The web page comes next. Until then everything is done through its [interface for programs](#using-it), by a script, an assistant or the command line. Nothing is taken over from an earlier version. For a subflux with series and a page, run a released `main` tag.

## What it does

- Asks Radarr and Sonarr every 30 seconds what is new, and looks at what lies beside and inside each video.
- Says which subtitles are missing, by languages you choose. A subtitle track inside the video counts.
- Asks the subtitle sites you switched on, refuses what is for another film, episode or cut, and takes the release nearest to yours.
- Times each subtitle against a subtitle track in the video, so that it fits.
- Tells Plex and Jellyfin, which then show the new subtitle right away.
- Saves nothing by itself until you say so. At first you can let it only choose, and look at its choices.

What it saved it knows again, also under another name or in another folder. A subtitle you chose or uploaded yourself is locked, and the app leaves it alone. When a disk is not mounted, it concludes nothing and waits.

## Who it is for

People who run Radarr, Sonarr or both on a Docker host and want subtitles without picking them by hand. You need the API key of each, and your videos mounted where subflux may write.

| Site | What it has | What it needs |
| --- | --- | --- |
| OpenSubtitles | Most languages | Your account and an API key of your own |
| SubSource, SubDL | Most languages | An API key of your own |
| YIFY Subtitles, MovieSubtitles.org | Many languages | Nothing |
| HDBits | Subtitles of its torrents | Your account and its passkey |
| Assrt | Chinese and English | An API token of your own |
| Subs.ro | Romanian and a few others | An API key of your own |
| SubX | Spanish, from Subdivx | An API key of your own |
| Jimaku | Japanese | An API key of your own |
| Gestdown | Episodes, from Addic7ed | Nothing |
| BetaSeries | Episodes, English and French | An API key of your own |
| TVsubtitles.net | Episodes, many languages | Nothing |
| AnimeTosho, TsukiHime | Anime, from the releases they list | Nothing |

Every key is your own: subflux brings none, and a site without one stays off. Each site is read through its official interface, but four: YIFY Subtitles, MovieSubtitles.org and TVsubtitles.net have none, and SubX hands on what Subdivx has. Those get at most one request in 10 seconds, their `robots.txt` counts, and one that says no is left alone for an hour. A site that refuses your key is asked no more until you change it.

Consider [Bazarr](https://github.com/morpheus65535/bazarr) if you want a web page, more sites or an install without Docker.

subflux is free software under the AGPL-3.0-or-later license.
<!-- hub-overview END -->

## Quick start

```yaml
services:
  subflux:
    image: ghcr.io/cplieger/subflux:dev
    container_name: subflux
    restart: unless-stopped
    user: "1000:1000"
    ports:
      - "8374:8374" # encrypted, for programs, scripts and assistants
    volumes:
      - "/opt/appdata/subflux:/config"
      - "/path/to/films:/movies"
```

1. Make the folder for its data with `sudo install -d -o 1000 -g 1000 /opt/appdata/subflux`, or for the user you put in `user:`. That user must be allowed to write beside your films.
2. Mount your films under the same path that Radarr shows, such as `/movies`. If you cannot, subflux takes a second name for each folder.
3. Start it with `docker compose up -d`.
4. Make the first account: `docker exec subflux /subflux call people.first '{"name":"ann"}'`. It prints a code, which is the password for the first sign-in. Only somebody on the server can do this.

Then say where everything is. On the server each call of the app is a command, and needs no sign-in:

```sh
docker exec subflux /subflux calls                     # every call, one line each
docker exec subflux /subflux calls settings.save_sources   # what one takes
docker exec subflux /subflux call settings.get_languages   # how it stands, and the If-Match a save needs
docker exec subflux /subflux call settings.save_languages \
  '{"If-Match":"\"default\"","wanted":[{"language":"fr","kinds":["plain"]}],"rules":[],"close_forms":false,"ignored":["pgs","vobsub"]}'
```

The settings to make first are `folders` (your media folders), `sources` (the address and key of Radarr and Sonarr), `languages`, `site_...` for each site you want, and `servers` if you have Plex or Jellyfin. A save checks them: a wrong key or an address where nothing answers is refused, with the field it is about.

## Using it

Everything subflux can do is a call. The description is part of the app: `/api/reference` to read, `/api/openapi.json` for programs. Make a key for a script or an assistant with `keys.make` after signing in, and give it only what it needs. With `?mine=true` both addresses show a key only the calls it opens:

| Permission | What it allows |
| --- | --- |
| `library.read` | See films, what is missing, and the history |
| `subtitles.fetch` | Search, choose and download; this uses up the daily numbers of the sites |
| `subtitles.edit` | Upload, lock and time subtitles, and delete those subflux saved |
| `subtitles.delete` | Delete files subflux did not save |
| `library.scan` | Read Radarr, Sonarr and the folders again |
| `settings.edit`, `connections.edit` | Change the settings; change addresses and keys |

A usual round: `titles.list` with `show=missing`, then `search.start` for one film, one season or one video, and `titles.get` to see what came of it. To choose yourself: `offers.list`, then `offers.take`. [How subflux works](docs/how-it-works.md) says what the words mean.

By itself the app does nothing until the setting `search.by_itself` says `choose` or `save`. With `choose` it fetches and times what it would take, and puts nothing beside your videos: look at it with `choices.list` and `choices.text`. That uses the daily numbers of the sites, and nothing is fetched again when you change to `save`. With `save`, a new film is searched for as soon as Radarr has it, and older ones follow, ten a day unless you allow more.

## Environment

Everything else is a setting inside the app.

| Variable | What it is for | Default |
| --- | --- | --- |
| `SUBFLUX_URL` | The https address people open the app under, such as `https://subflux.example.org` | none: by its IP address |
| `SUBFLUX_PROXY_SECRET_FILE` | File with the secret your reverse proxy sends as `X-Proxy-Secret` | none |
| `SUBFLUX_PROXY` | Instead of a secret: the addresses of the proxies in front, with commas between | none |
| `SUBFLUX_OPS` | Address for `/healthz` and `/metrics`; `0.0.0.0:8375` to let Prometheus in | `127.0.0.1:8375` |
| `SUBFLUX_OPS_NAMES` | The names others ask that address by, such as `subflux` for a container beside it | none |
| `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY` | The proxy for what subflux asks outside | none |

| Port | What it is |
| --- | --- |
| `8374` | The app, encrypted |
| `8373` | The app, plain, for a proxy on the same machine and for keys at home |
| `8375` | Health and numbers |

| Mount | What it holds |
| --- | --- |
| `/config` | `subflux.db` (settings, history, locks), `accounts.db`, the key for stored secrets in `key/`, certificates in `tls/`, and a copy of all data each night in `copies/` |
| your films | Where subtitles are saved beside each video |

## When something is wrong

`docker exec subflux /subflux call problems.list` says what is wrong right now and what helps: a media folder that is not there, a source that does not answer, a site that refuses your key. The same stands in the numbers, and [alert rules](alerts/promql.yaml) for Prometheus come with this repository.

- **A film is missing in the list.** `sources.list` says when Radarr was last read, and which films have no TMDB number. For those nothing is searched.
- **Nothing is found.** `titles.get` says for each wanted subtitle what the last search came to. A site that had nothing is asked again after a week, then later each time. A search you start yourself asks at once.
- **A subtitle does not fit.** `timings.propose` measures it, `timings.save` moves it, `timings.reset` brings the timing of its maker back.
- **An update went wrong.** Stop the app and run its image once with the command `go-back`, then start the version before. `restore` brings back a copy of a night.

## Documents

- [How subflux works](docs/how-it-works.md): how it chooses, times and saves, and what the words mean.
- [Security](docs/hardening.md): accounts, keys, encryption, a proxy in front, and what the image holds.
- [Monitoring](docs/monitoring.md): health, numbers and alerts.

## Credits

- [FFmpeg](https://ffmpeg.org/) and [x264](https://www.videolan.org/developers/x264.html) are built into the image to read subtitle and audio tracks.
- The timing engine is a Go port of the alignment algorithm in [alass](https://github.com/kaegi/alass) by [@kaegi](https://github.com/kaegi).
- The audio timing uses a port of the voice-activity detector from the [WebRTC project](https://webrtc.org/), re-tuned for film audio.
- Chinese and English subtitle search is provided by [Assrt](https://assrt.net/).

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md).

## Disclaimer

This project is built with care and follows security best practices, but it is intended for personal / self-hosted use. No guarantees of fitness for production environments. Use at your own risk.

This project was built with AI assistance. The human maintainer defines architecture, supervises implementation, and makes all final decisions.

## License

AGPL-3.0-or-later. See [LICENSE](LICENSE). The image carries the license text of every bundled component under `/usr/share/licenses/`.

The image bundles two upstream programs built from source, both GPL-2.0-or-later: [FFmpeg](https://ffmpeg.org/) (the `FFMPEG_VERSION` pin in the Dockerfile, fetched as the `n<version>` tag archive of <https://github.com/FFmpeg/FFmpeg>) and [x264](https://www.videolan.org/developers/x264.html) (the `X264_COMMIT` pin, cloned from <https://code.videolan.org/videolan/x264.git>). The build applies no patches; this repository's Dockerfile, together with those two pinned sources, is the complete build recipe, which is how the GPL source offer for the shipped binaries is met.

Three upstream projects are ported rather than bundled: into `internal/subsync`, the alignment algorithms of [alass](https://github.com/kaegi/alass) (GPL-3.0-or-later, which section 13 of the GPLv3 lets an AGPL-3.0 program contain) and the voice activity detector of [WebRTC](https://webrtc.googlesource.com/src/) (BSD-3-Clause); into `internal/subtitleenc/icu`, the charset detector of [ICU](https://github.com/unicode-org/icu) (Unicode-3.0). Their license texts, with the files that carry the ported and imported code, are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Release names are read by the `releasename/upstream` package of [arrapi](https://github.com/cplieger/arrapi), at the version `go.mod` pins: it is GPL-3.0-or-later, holds Sonarr's and Radarr's patterns (GPL-3.0) and TRaSH-Guides' custom formats (MIT), and its notices are in its own THIRD_PARTY_NOTICES.md.
