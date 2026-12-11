# HDBits recorded answers

## Numbering scheme capture (2026-12-06)

On 2026-12-06 at 22:1x UTC, with subflux's User-Agent, HDBits was asked for The Office (US) season 4, whose 4x3 TVDB's aired order (`Dunder Mifflin Infinity (1)`, SkyHook `internal/episodematch/testdata/skyhook/73244.json`) and TMDB's (`Launch Party`, `https://www.themoviedb.org/tv/2316/season/4`) give different episodes: `POST /api/torrents` with `{"tvdb":{"id":73244,"season":4}}`. The 10 torrents are season packs, each with `tvdb.episode` 0, so the answer names no episode and does not tell the order. The episode query sends the TVDB id with a season, so the entry takes TVDB-numbered episodes only; a capture naming one order's episode is owed.
