# SubSource recorded answers

## Numbering scheme capture (2026-12-06)

On 2026-12-06 at 22:1x UTC, with subflux's User-Agent, SubSource was asked for The Office (US) 4x3, a number TVDB's aired order (`Dunder Mifflin Infinity (1)`, SkyHook `internal/episodematch/testdata/skyhook/73244.json`) and TMDB's (`Launch Party`, `https://www.themoviedb.org/tv/2316/season/4`) give different episodes: `/api/v1/movies/search?searchType=imdb&imdb=tt0386676&season=4` (movieId 92045), then `/api/v1/subtitles?movieId=92045&language=english&seasonNumber=4&episodeNumber=3&limit=100`. The 17 items are season packs and other episodes' files (`S04E09`, `S04E10`, `season 4 eps 5`), none with a title or id for 4x3, so the answer does not tell which order `seasonNumber` and `episodeNumber` take. Both requests send the season, so the entry takes TVDB-numbered episodes only, the numbering subflux has asked SubSource in; a capture naming one order's episode is owed.
