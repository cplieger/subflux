# Recorded Jellyfin answers

Each file under `answers/` is one answer a server wrote, in jellyapi's recorded-answer shape: `request` (the method and request URI, then what was asked; a `Media/Updated` request ends with the JSON body it sent), `jellyfin` (the server version that answered), `status`, `headers` (`Content-Type` and `Server` only) and `body` (the answer's bytes). The tests replay them through jellyapi's real client.

| File | Server | What it shows |
|---|---|---|
| `answers/virtual-folders-probe.json` | Jellyfin 12.4.0 | `GET /Library/VirtualFolders` with four libraries: movies at `/srv/jfmedia/movies`, tvshows at `/srv/jfmedia/tv`, and movies at `/srv/jfmedia/x/Movies` and `/srv/jfmedia/y/Movies` |
| `answers/virtual-folders-kinds.json` | Jellyfin 12.4.0 | the same libraries plus `music` at `/media/music`, `books` at `/media/books` and a library with no content type at `/media/mixed`, which carries no `CollectionType` key |
| `answers/media-updated-videofile.json` | Jellyfin 12.4.0 | `POST /Library/Media/Updated` reporting a movie's video file as `Modified`: 204 |
| `answers/items-by-id-streams.json` | Jellyfin 12.4.0 | `GET /Items?Ids=…` of a movie with its sources and streams: an embedded English subtitle and an external French `.fr.srt`. It was asked without `IsMissing=false`, which jellyapi sends today |
| `answers/emby-virtual-folders.json` | Emby 4.10.3.0 | Emby's library list under its `/emby` base path, whose `ItemId` values are small numbers that jellyapi refuses |
| `answers/items-by-name-no-hit.json` | Jellyfin 12.4.0 | copied from jellyapi v1.0.0-dev.5's `testdata/answers/`: a Movie search for a name no item has, counted zero |

The first two came from one throwaway server on 10 Dec 2026; `media-updated-videofile`, `items-by-id-streams` and the Emby list from throwaway servers on 4 and 5 Dec 2026. Before committing, every 32-digit hex value (item, library, source and server ids, ETags, image tags, Emby's `Guid`) was replaced by a sequential placeholder, one mapping per recording session (`…101` up for the first two, `…901` up for the others), and every header other than `Content-Type` and `Server` was dropped. No request carried a credential.
