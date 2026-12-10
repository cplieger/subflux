# Recorded Plex answers

Every answer here came from a real Plex Media Server. None carries a token, a `machineIdentifier` or a host path; section uuids read `00000000-0000-4000-8000-00000000000N`, N the section key.

## Whole answers

Each file in `search/`, `metadata/`, `refresh/` and `sections/` is one JSON object: `request` (the request line, then what was asked), `pms` (the server version), `status`, `headers` (`Content-Type` and `X-Plex-Protocol`) and `body`. Each request is the one plexapi v4 sends, with `Accept: application/json`; a search asks `X-Plex-Container-Start=0&X-Plex-Container-Size=100`. The tests serve each under its own request line, and a few under another key or section where the same answer stands for one the recording didn't ask.

Recorded from Plex Media Server 1.43.7.11114, unclaimed and reached from an allowed network, with sections `Probe Movies` (key 1) at `/data/plexmedia/movies`, `Probe TV` (key 2) at `/data/plexmedia/tv`, `X Movies` (key 3) at `/data/plexmedia/x/Movies` and `Y Movies` (key 4) at `/data/plexmedia/y/Movies`, and in later layouts `Probe Movies Again` (key 5) over the same folder as key 1, `Kids` (key 6) at `/data/plexmedia/movies/Kids`, a music section (key 7) and a photo section (key 8):

| File | What it shows |
| --- | --- |
| `sections/sections-probe.json` | the four sections keys 1 to 4 |
| `sections/sections-owners.json` | plus keys 5 and 6 |
| `sections/sections-kinds.json` | plus the music and photo sections |
| `search/counted-zero.json` | a file no item holds: `size` 0, `totalSize` 0 |
| `search/movie-hit.json`, `metadata/movie-hit-3.json` | the movie's file, item 3, with an English sidecar |
| `search/show-hit.json`, `metadata/show-hit-9.json` | an episode's file in the show section (`type=4`), item 9 |
| `search/two-episode-file.json`, `metadata/two-episode-file-11.json`, `-12.json` | one file holding two episodes, items 11 and 12 |
| `search/multipart.json`, `metadata/multipart-2.json` | the second part of a two-part movie, item 2 holding both parts |
| `search/case-only.json`, `metadata/case-only-3.json` | the movie's path lowercased: Plex lists item 3, whose part is not that path |
| `search/shared-folder-a.json`, `-b.json`, `metadata/shared-folder-a-3.json`, `shared-folder-b-18.json` | the movie's file in keys 1 and 5, over one folder: item 3 and item 18 |
| `search/xy-x.json`, `xy-y.json`, `metadata/xy-x-13.json`, `xy-y-15.json` | each copy of one movie in X and Y Movies |
| `search/replacement-gone.json` | the movie's file while it is removed, after a scan and an emptied trash: counted zero |
| `search/replacement-after.json`, `metadata/replacement-after-19.json` | the same file once restored and scanned: a new item 19 |
| `refresh/refresh-held.json` | `PUT /library/metadata/19/refresh`: 200 |
| `refresh/refresh-removed.json` | `PUT /library/metadata/3/refresh` for the removed item: 404 with the protocol marker |

Recorded from Plex Media Server 1.43.6.11212 with key 1 at `/data/plexmedia/movies`:

| File | What it shows |
| --- | --- |
| `search/unpaged-hit.json` | the movie's file searched with no page asked: no `totalSize` |
| `search/unpaged-miss.json` | a file no item holds, searched with no page asked: `size` 0 and no `totalSize` |
| `metadata/embedded-and-sidecar-2.json` | a movie whose part has an embedded English track and a French sidecar |
| `metadata/spelling-streams-2.json` | the same item after a sidecar per spelling was written beside it and the item refreshed: the subtitle rows the server listed for it then, set into the item answer above |

## Bodies

From plexapi's own recordings (Plex Media Server 1.43.4), a body only:

| File | What it shows |
| --- | --- |
| `movie-two-sidecars.json` | a movie with many embedded subtitle tracks and two sidecars |

`spellings.json` is the spelling table: how Plex Media Server 1.43.4 labels each sidecar spelling subflux writes.
