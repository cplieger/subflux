# Recorded Jellyfin answers

Each file under `answers/` is one answer a server wrote, in jellyapi's recorded-answer shape: `request` (the method and request URI, then what was asked; a `Media/Updated` request ends with the JSON body it sent), `jellyfin` (the server version that answered), `status`, `headers` (`Content-Type` and `Server` only) and `body` (the answer's bytes). The tests replay them through jellyapi's real client.

| File | Server | What it shows |
|---|---|---|
| `answers/virtual-folders-probe.json` | Jellyfin 12.4.0 | `GET /Library/VirtualFolders` with four libraries: movies at `/srv/jfmedia/movies`, tvshows at `/srv/jfmedia/tv`, and movies at `/srv/jfmedia/x/Movies` and `/srv/jfmedia/y/Movies` |
| `answers/virtual-folders-kinds.json` | Jellyfin 12.4.0 | the same libraries plus `music` at `/media/music`, `books` at `/media/books` and a library with no content type at `/media/mixed`, which carries no `CollectionType` key |
| `answers/virtual-folders-photos.json` | Jellyfin 12.4.0 | the libraries of `virtual-folders-kinds` plus a `homevideos` library at `/media/photos` |
| `answers/virtual-folders-owners.json` | Jellyfin 12.4.0 | the libraries of `virtual-folders-photos` plus two movies libraries over one folder `/media/shared` and a movies library at `/srv/jfmedia/movies/Kids`, nested in the one at `/srv/jfmedia/movies` |
| `answers/media-updated-videofile.json` | Jellyfin 12.4.0 | `POST /Library/Media/Updated` reporting a movie's video file as `Modified`: 204 |
| `answers/items-by-id-streams.json` | Jellyfin 12.4.0 | `GET /Items?Ids=…` of a movie with its sources and streams: an embedded English subtitle and an external French `.fr.srt`. It was asked without `IsMissing=false`, which jellyapi sends today |
| `answers/emby-virtual-folders.json` | Emby 4.10.3.0 | Emby's library list under its `/emby` base path, whose `ItemId` values are small numbers that jellyapi refuses |
| `answers/items-by-name-no-hit.json` | Jellyfin 12.4.0 | copied from jellyapi v1.0.0-dev.5's `testdata/answers/`: a Movie search for a name no item has, counted zero |
| `answers/refresh-item.json` | Jellyfin 12.4.0 | copied from jellyapi v1.0.0-dev.5's `testdata/answers/`: `POST /Items/{id}/Refresh` of a movie with `metadataRefreshMode=Default`: 204 |
| `answers/spelling-streams.json` | Jellyfin 12.4.0 | `GET /Items?Ids=…` of `Spelling Film (2020)` after a refresh, with one sidecar per segment of the Plex spelling table beside it: the 43 external streams as Jellyfin read them |

Each file under `chains/` is one label lookup as a JSON array of such answers, in the order the lookup asked for them; each later request names exactly the ids an earlier answer gave. The tests replay a chain strictly in order, so a request that isn't the chain's next one fails.

| File | Server | What it shows |
|---|---|---|
| `chains/chain-movie.json` | Jellyfin 12.4.0 | the Movie search `Probe Movie` in a movies library, then the read of its one hit: a source at the video's path with an external `.en.srt` |
| `chains/chain-video.json` | Jellyfin 12.4.0 | the Video search `Sample Clip` in a home videos library, then the read of the hit |
| `chains/chain-episode.json` | Jellyfin 12.4.0 | the Series search `Probe Show`, the episodes under that series (titled `Pilot` and `The Second` by their `.nfo` files), the read of both; then the Episode search `Probe Show`, which finds nothing |
| `chains/chain-movie-versions.json` | Jellyfin 12.4.0 | the Movie search `Film` (two hits, one in the video's folder), then the read: one movie whose `Path` is the 2160p file, with a source per version file, each with its own `.en.srt` |
| `chains/chain-episode-versions.json` | Jellyfin 12.4.0 | the Series search `Version Show`, its one episode for two version files, and the read: a source per version, each with its own sidecar |
| `chains/chain-untyped-movie.json` | Jellyfin 12.4.0 | in a library with no content type, the Movie search `Mixed Film` finds a movie in its own folder; the read |
| `chains/chain-untyped-episode.json` | Jellyfin 12.4.0 | the same library: the Movie search `Season 01` and the Video search `Mixed Show - S01E01` find nothing, the Series search `Mixed Show` finds the series; its episodes; the read |
| `chains/chain-capped.json` | Jellyfin 12.4.0 | the Movie search `Cap Film` over 102 matching movies, counted 100 with 100 rows (the search's candidate cap), the asked `Cap Film (2020)` among them; the read of it |
| `chains/chain-shared-name.json` | Jellyfin 12.4.0 | `Shared Film` searched in X Movies and the read of its hit (`.en.srt`), then the same in Y Movies (`.fr.srt`) |
| `chains/chain-two-episode-file.json` | Jellyfin 12.4.0 | the Series search `Probe Show`, its three episodes, one of them the file `Probe Show - S01E03-E04.mkv` (one episode numbered 3 to 4), and the read of all three: that file's source carries its `.en.srt` |

The chains but `chain-two-episode-file`, the four `virtual-folders-*` lists of Jellyfin libraries and `spelling-streams` came from one throwaway server on 10 Dec 2026, with remote metadata off so every name came from the folders and files; `chain-two-episode-file` from a second throwaway server set up the same way that day, holding the same Probe TV library with the two-episode file added; `media-updated-videofile`, `items-by-id-streams` and the Emby list from throwaway servers on 4 and 5 Dec 2026. Before committing, every 32-digit hex value (item, library, source and server ids, ETags, image tags, Emby's `Guid`) was replaced by a sequential placeholder, one mapping per recording session (`…101` up for the first 10 Dec server, `…901` up for the others; the second 10 Dec server's library, server, series, season and first two episodes keep the first server's placeholders, its other values `…301` up), and every header other than `Content-Type` and `Server` was dropped. No recording holds a credential.

`spellings.json` is the spelling table: how Jellyfin 12.4.0 labels each sidecar spelling subflux writes, read from `answers/spelling-streams.json`.
