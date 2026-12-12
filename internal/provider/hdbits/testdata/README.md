# HDBits recorded answers

## Numbering scheme capture (2026-12-06)

On 2026-12-06 at 22:1x UTC, with subflux's User-Agent, HDBits was asked for The Office (US) season 4, whose 4x3 TVDB's aired order (`Dunder Mifflin Infinity (1)`, SkyHook `internal/episodematch/testdata/skyhook/73244.json`) and TMDB's (`Launch Party`, `https://www.themoviedb.org/tv/2316/season/4`) give different episodes: `POST /api/torrents` with `{"tvdb":{"id":73244,"season":4}}`. The 10 torrents are season packs, each with `tvdb.episode` 0, so the answer names no episode and does not tell the order. The episode query sends the TVDB id with a season, so the entry takes TVDB-numbered episodes only; a capture naming one order's episode is owed.

## Film title and year

`torrents-imdb-1375666.json` keeps only each torrent's `id` and `name`. A film's candidates take their title and year from the torrent's `imdb` object (`englishtitle`, `originaltitle`, `year`), whose keys follow Radarr's HDBits client (`src/NzbDrone.Core/Indexers/HDBits/HDBitsApi.cs`); `TestSearchKeepsFilm` serves one such object. A film matched by IMDb id, never its identifying id under Radarr, needs that title to be written automatically; a torrent with no `imdb` object leaves its candidates for manual search.
