# MovieSubtitles.org recorded answers

Requests to `www.moviesubtitles.org` on 2026-12-08 between 07:25:40 and 07:28:26 UTC, at least 10 seconds apart, with the User-Agent `subflux/dev (+https://github.com/cplieger/subflux)`, no cookie, and no redirect followed. A search is `POST /search.php` with an `application/x-www-form-urlencoded` UTF-8 body `q=<text>`; every other request is a GET. Every answer is as served, no page hand-written and nothing redacted.

| File | Request and answer |
|---|---|
| `robots.txt` | `/robots.txt`: 200 with an empty body, which has no group, so every path is allowed (RFC 9309 2.2.1) |
| `search-inception-2010.html` | `q=Inception 2010`: 200, 3 hits, `/movie-411.html` `2010 (1984)`, `/movie-5012.html` `Inception (2010)` and `/movie-9433.html` `2010: The Year We Make Contact (1984)`; `search.headers` holds its headers |
| `movie-5012.html` | `/movie-5012.html`: Inception (2010), 61 blocks in 12 labels, 10 of them with `parts` 2 |
| `download-89836.headers`, `download-89836.zip` | `/download-89836.html`: 302 to `/files/Inception_2010.en.zip` with no body; that file: 200 `application/zip`, 51,809 bytes, one member `Inception (2010).en.srt` |
| `download-61073.headers`, `download-61073.zip` | the 2-part English block 61073 (`DVDRip.ARROW`): 302 to `/files/Inception_2010.DVDRip.ARROW.en.zip`; that ZIP holds `Inception.DVDRip.ARROW.part1.en.srt` and `Inception.DVDRip.ARROW.part2.en.srt`, one per disc |
| `search-amelie-2001.html` | `q=Amélie 2001`: 200, 3 hits, `/movie-408.html` `2001: A Space Odyssey (1968)`, `/movie-409.html` `2001 Maniacs (2005)` and `/movie-4927.html` `Amelie (Le fabuleux destin d'Amélie Poulain) (2001)` |
| `search-amelie.html` | `q=Amélie`: 200, 2 hits, `/movie-4927.html` and `/movie-6371.html` `Signora senza camelie, La (The Lady Without Camelias) (1953)` |
| `movie-4927.html` | `/movie-4927.html`: Amelie (2001), 6 blocks (4 `english`, 1 `portugese(br)`, 1 `russian`), each `<b>` repeating the hit's title with its other title in parentheses |
| `search-nohit.html` | `q=Qwzxv Nonexistent Film 2001`: 200, 28 hits on the words `Film` and `2001` alone, none of them the title asked |
| `search-none.html` | `q=Qwzxvbnm`: 200 with no hit |
| `movie-99999999.html`, `movie-99999999.headers` | a film id the site lacks: 404, body `Movie not found` |
| `download-99999999.headers` | a subtitle id the site lacks: 404 with no body |

The capture's request log, every body's headers and the script that sent the requests are in the capture folder `capture-moviesubtitles-20261208T072540Z/` of the build's fixtures, with `hosts.md`.

## Refusal check

The known-positive chain (`q=Inception 2010`, `movie-5012.html`, download 89836's 302 and its ZIP) gave the 2026-12-05 reference's structure at every step: the same 3 hits, the same 61 blocks, the same `Location` and a byte-identical ZIP. No request answered 403, 429 or 503, a challenge page or a non-ZIP download, so the site does not refuse subflux's User-Agent.

## What the capture showed

- The site matches a search by its words, not the phrase: `q=Inception 2010` also answers `2010 (1984)`, and `q=Qwzxv Nonexistent Film 2001` answers 28 films holding `Film` or `2001`. A hit is `<a href="/movie-<id>.html">Title (year)</a>`, or `Title (other title) (year)` when the film has a second title. The site moves a leading article to the end: `Happy Film, The (2016)`, `Film with Me in It, A (2008)`, `Signora senza camelie, La (1953)`.
- `q=Amélie 2001` finds Amelie (2001) on the first search, its title spelled `Amelie` and its other title `Le fabuleux destin d'Amélie Poulain`.
- A film page's block is `<a href="/subtitle-<id>.html" title="Download <label> subtitles">` holding a `<b>` that reads `<title> <year> <label> subtitles (<rip>.<release>)`, or `()` when the uploader named none, followed by `Rip`, `release` and `parts` cells. The page's site-wide statistics list 13 labels with their flag images; its blocks show 12.
- A download page answers 302 to `/files/<name>.zip` on the same host, with no body. A 2-part block's ZIP holds one file per disc.
- A film id or subtitle id the site lacks answers 404.
- No 403, 429, 503 or other 5xx was answered. The tests that need one answer it with the status alone and a recorded body; those answers are written, not recorded.

## Labels

A block's language is its link's `title="Download <label> subtitles"` label. Block-attested: a recorded block carries it. Page-listed: only the statistics table of the film pages lists it.

| Label | Tag | Evidence |
|---|---|---|
| `arabic` | `ar` | block-attested (`movie-5012.html`) |
| `english` | `en` | block-attested |
| `french` | `fr` | block-attested (`movie-5012.html`) |
| `german` | `de` | block-attested (`movie-5012.html`) |
| `greek` | `el` | block-attested (`movie-5012.html`) |
| `hungarian` | `hu` | block-attested (`movie-5012.html`) |
| `italian` | `it` | block-attested (`movie-5012.html`) |
| `polish` | `pl` | block-attested (`movie-5012.html`) |
| `portugese(br)` | `pt-BR` | block-attested (`movie-5012.html`, `movie-4927.html`), the site's spelling |
| `russian` | `ru` | block-attested |
| `spanish` | `es` | block-attested (`movie-5012.html`) |
| `turkish` | `tr` | block-attested (`movie-5012.html`) |
| `ukrainian` | `uk` | page-listed (`ua.gif` `ukrainian - 174` in the statistics table) |

## Owed

- A 403, 429, 503 and other 5xx from the site: none was answered, so their tests use written answers (above).
- A `ukrainian` block: none of the recorded films carries one.
