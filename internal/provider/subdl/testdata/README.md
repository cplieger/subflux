# SubDL recorded answers

`search-403.json`, `search-movie-tt1375666.json` and `search-tv-tt0903747-s01e01.json` are the Fixture capture's of 2026-11-06. The rest were recorded on 2026-12-06 at 22:1x UTC with subflux's User-Agent, 10 s apart, the key redacted to `REDACTED`:

| File | Request |
|---|---|
| `search-tv-tt0386676-s04e03-imdb.json` | `/api/v1/subtitles?type=tv&imdb_id=tt0386676&season_number=4&episode_number=3&languages=EN&subs_per_page=30&comment=1&releases=1` |
| `search-tv-tmdb2316-s04e03.json` | the same with `tmdb_id=2316` |
| `search-tv-theoffice-s04e03-name.json` | the same with `film_name=The Office` |

The Office (US) numbers 4x3 differently in TVDB's aired order (`Dunder Mifflin Infinity (1)`, SkyHook `internal/episodematch/testdata/skyhook/73244.json`) and TMDB's (`Launch Party`). All three paths answer the same items: 13 season packs and one two-episode file, `The Office (US).S04E03-04.Dunder Mifflin Infinity.SDTV-SiCKBEARD.en`. The adapter drops all 14, and no single-episode item names an order, so the capture does not tell which order the paths take. Every episode query sends a season and an episode, so the entry takes TVDB-numbered episodes only, the numbering subflux has asked SubDL in, until a capture names one order's episode. TMDB's order is its season page, `https://www.themoviedb.org/tv/2316/season/4`, recorded the same evening.
