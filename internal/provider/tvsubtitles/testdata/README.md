# TVsubtitles.net recorded answers

Read-only GETs to `www.tvsubtitles.net` on 2026-12-08 between 01:16:07 and 01:18:47 UTC, 10 seconds apart, with the User-Agent `subflux/dev (+https://github.com/cplieger/subflux)`, no cookie, and no redirect followed. Every answer is as served, no page hand-written, but for one redaction: the pages' third-party ad script names an ad-network zone id in its path, which gitleaks reads as a key, so it reads `redacted-ad-zone` here. The adapter reads no script but the download page's own.

| File | Request and answer |
|---|---|
| `robots-404.html` | `/robots.txt`: 404, so every path is allowed (RFC 9309 2.3.1.3) |
| `tvshows.html` | `/tvshows.html`: 200, the show index, 2,810 rows read as UTF-8 as its `<meta>` declares; `tvshows.headers` holds its headers |
| `tvshow-133-1.html` | `/tvshow-133-1.html`: Breaking Bad's season 1, 7 rows |
| `episode-8080.html` | `/episode-8080.html`: Breaking Bad 1x01, 21 `subtitlen` blocks |
| `download-12100.html` | `/download-12100.html`: 200 HTML whose script joins `var s1` to `var s4` into `files/Breaking Bad_1x01_DVDRip.ORPHEUS.en.zip` |
| `download-12100.zip` | `/files/Breaking%20Bad_1x01_DVDRip.ORPHEUS.en.zip`: 200 `application/zip`, one member `Breaking Bad - 1x01 - Pilot.DVDRip.ORPHEUS.en.srt` |
| `tvshow-84-1.html` | `/tvshow-84-1.html`: Firefly's season 1 in the site's own order, 15 rows |
| `episode-5332.html` to `episode-5335.html` | Firefly's rows 1x12 (`Trash`, 7 blocks), 1x13 (`The Message`, 8), 1x14 (`Heart of Gold`, 8) and 1x15 (`The Message`, 7) |
| `download-6102.html`, `download-6102.zip` | the 1x14 English block's download page, naming `files/Firefly_1x14_en.zip`, and that ZIP, one member `Firefly - 1x14 - Heart of Gold.en.srt` |
| `tvshow-437-1.html` | `/tvshow-437-1.html`: `Belphégor` (index row `tvshow-437-4.html`, years `1965`), 4 rows |
| `tvshow-84-2.html` | `/tvshow-84-2.html`, a season the site lacks: 200 with no episode row |
| `episode-99999999.html` | an episode id the site lacks: 200 with no `subtitlen` block |
| `download-99999999.headers` | a subtitle id the site lacks: 302 to `/subtitle-99999999.html` with no body |

The capture's request log, every body's headers and the script that sent the requests are in the capture folder `capture-tvsubtitles-20261208T011607Z/` of the build's fixtures, with `hosts.md`.

## Refusal check

The known-positive chain (Breaking Bad's index row, its season 1 page, episode 1x01, download 12100 and its ZIP) gave the 2026-12-05 reference's structure at every step: the index row `tvshow-133-5.html` with years `2008-2013`, the 1x01 row `episode-8080.html`, 21 blocks, the same four script pieces and a 17,627-byte ZIP with the same member. No step answered 403, 429 or 503, a challenge page or a non-ZIP download, so the site does not refuse subflux's User-Agent. Firefly's season page holds the reference's 15 rows in the same order and titles.

## What the capture showed

- An index row is `<a href="tvshow-<id>-<last season>.html"><b>title</b></a>` followed by a years cell (`2008-2013`, `1965`). 2,810 rows, 6 more than on 2026-12-05. Titles repeat: two `Beauty and the Beast` rows (`1987-1990`, `2012-2016`), two `Accused` (`2010-2012`, `2023`), two `Five Days` (`2007-2010`, `2010-2010`), so a title two rows match is settled by the years cell's first year.
- A season row pairs `<td>NxNN</td>` with `<a href="episode-<id>.html"><b>title</b></a>`. Firefly's 1x12 to 1x15 follow neither TVDB order: 1x12 `Trash`, 1x13 `The Message`, 1x14 `Heart of Gold`, 1x15 `The Message`. A season the site lacks answers 200 with no rows, and its last row links `episode-84-1.html`, "All episodes", with no `NxNN`.
- An episode page's block is `<a href="/subtitle-<id>.html"><div title="Download <Language> subtitles" class="subtitlen">` holding an `<h5>` that starts with the flag image `images/flags/<code>.gif` and reads `<show> <NxNN> (<rip>.<release>)`, or `<show> <NxNN>` with no release. An episode the site lacks answers 200 with no blocks.
- A download page answers 200 HTML whose script joins `var sN` pieces into a `files/` path relative to the site's root; an unknown id answers 302 to its subtitle page with no body. Both recorded downloads are ZIPs of one subtitle file.
- No 403, 429, 503 or other 5xx was answered. The tests that need one answer it with the status alone and the recorded headers of `tvshows.headers` (`Server: Apache/2.4.6 (CentOS)`, `Content-Type: text/html; charset=utf-8`); those answers are written, not recorded.

## Flag codes

A block's language is its `<h5>` flag code. Block-attested: a recorded block carries it. Page-listed: only the site's language links show it (the 24 flag images of `episode-8080.html`'s language bar).

| Code | Tag | Evidence |
|---|---|---|
| `br` | `pt-BR` | block-attested (`episode-8080.html`, `episode-5334.html`: "Portuguese(br)") |
| `de` | `de` | block-attested |
| `en` | `en` | block-attested |
| `es` | `es` | block-attested (`episode-8080.html`) |
| `fr` | `fr` | block-attested |
| `gr` | `el` | block-attested |
| `hu` | `hu` | block-attested (`episode-8080.html`) |
| `it` | `it` | block-attested (`episode-8080.html`) |
| `nl` | `nl` | block-attested (`episode-5332.html` to `episode-5335.html`: "Dutch") |
| `pl` | `pl` | block-attested (`episode-8080.html`) |
| `pt` | `pt-PT` | block-attested (`episode-8080.html`) |
| `ro` | `ro` | block-attested (`episode-8080.html`) |
| `ru` | `ru` | block-attested |
| `sv` | `sv` | block-attested (`episode-8080.html`) |
| `tr` | `tr` | block-attested (`episode-8080.html`) |
| `ua` | `uk` | block-attested (`episode-8080.html`) |
| `ar` | `ar` | page-listed |
| `bg` | `bg` | page-listed |
| `cn` | `zh` | page-listed; no script is claimed, since one file cannot tell the script of every `cn` file |
| `cz` | `cs` | page-listed |
| `da` | `da` | page-listed |
| `fi` | `fi` | page-listed |
| `jp` | `ja` | page-listed |
| `ko` | `ko` | page-listed |

## Owed

- A 403, 429, 503 and other 5xx from the site: none was answered, so their tests use written answers (above).
- A block for each page-listed code: none of the recorded episodes carries one.
