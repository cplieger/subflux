# How subflux works

This page explains how subflux finds, ranks, times and saves subtitles, and what it does when something fails. It is for readers who want to know why subflux picked a subtitle or paused a site.

## When subflux searches

subflux reads your library from its media sources, Sonarr and Radarr instances, and keeps no library of its own. It checks each source's import history every 30 seconds by default (`change_interval_ms` in [the `scan` settings](configuration.md#scan)), so a new download gets subtitles soon after it is imported. When a source refuses its API key or cannot be reached, subflux checks it again 1 minute later, then waits twice as long after each failed check, up to 30 minutes; a good check made when you save its settings ends the wait. A full library scan runs once a day by default (`whole_interval_ms`), 30 seconds after the container starts and then 24 hours after the previous scan ends, or at [an hour you choose](configuration.md#scan), and then a restart begins none unless one was missed. It fills gaps and looks for better matches.

A series or film the source no longer lists leaves subflux at the next full scan. Your locks and the search history stay, and count again when the title comes back. When a source suddenly lists less than half of its titles, and more than 10 are missing, subflux reports a problem with the source and keeps them all, because an application that starts with an empty database looks the same. The shorter list is accepted when you start a scan of the source, or after a day.

A full scan that is cut short by a restart resumes where it stopped. Items scanned within that last day, or the time you have set, are skipped. Before each full scan, subflux compares its database with the files on disk, so it corrects itself after you add or delete subtitle files by hand.

Each full scan of a source puts its videos in line, and subflux searches them one after the other. That is a round. Settings that have everything searched again, such as a new site, make a round for each source too. `searches.get` shows what subflux searches now, which sites it asks, what comes next and how many videos are left. `rounds.list` shows every round with what came of it: how many videos it searched, put off and dropped, and how many subtitles it found.

`searches.pause` stops everything subflux searches by itself, for example while a site has few downloads left for the day. The video that is being searched ends first. Searches you start still run. New downloads wait in line, and so does what `library.rescan` or other languages for a title bring. The pause lasts until `searches.resume`, also after a restart. After a day `status.get` shows the condition `searches_paused`, so that nobody forgets it. `rounds.drop` takes the rest of one round out of the line, and the next full scan brings those videos again.

## Search and fit

subflux searches fifteen subtitle sites through one interface: OpenSubtitles, Gestdown, SubSource, SubDL, BetaSeries, AnimeTosho, YIFY Subtitles, HDBits, TsukiHime, Jimaku, Subs.ro, Assrt, SubX, TVsubtitles.net and MovieSubtitles.org. It also reads the subtitle tracks already inside each video file with ffprobe. That is local inspection, not a site.

Each result first goes through an identity check. Nothing the site says may contradict the item: the IMDb, TVDB or TMDB ID it matched, the season and episode, the episode title and the year. Titles are compared with case, accents and other combining marks, and apostrophes ignored, so `Amelie` matches `Amélie` and `Bobs Burgers` matches `Bob's Burgers`. A result the site found for the show or movie but cannot place on the episode is offered in manual search only. So is a subtitle for one disc of a film cut in two, such as `CD1`, unless the video is that disc.

subflux then compares the result's release name with the video's and grades how closely they match. There is no score. The grade is one of five fit classes, best first:

1. `exact`: the site matched the video's file hash.
2. `same_release`: the same release group, with no difference in source, streaming service or frame rate.
3. `same_source`: the same source, such as BluRay, WEB or HDTV, with no difference in frame rate.
4. `other`: anything else.
5. `conflict`: a different cut, such as an extended edition, or a cam or screener against a retail release. A conflicting result is never downloaded automatically.

`search.min_fit` sets the lowest class downloaded automatically, `other` by default, and `search.min_fit_by_target` sets it per language. Results are ranked by language first: the exact language before a close variety, a human-made subtitle before a machine translation, the closest variety, and a subtitle made for the variant before one that only serves it. Fit comes next. `releases.compare` grades two names you give it in the same way. Equal results go by frame rate, streaming service and cut, then a single episode before a season pack, then the site's `priority` and name.

The best result is downloaded, timed and saved next to the video. subflux tries at most 3 results for one language and variant in a search: the next one when the first is for another cut of the video, cannot be read, or is not confirmed by the text track inside the video. The first that fits is saved. When none does, subflux saves the first of them as "Timing unverified". A video without such a track gets the first result. A result it already tried is not tried again for the same video for 30 days. When it had to check a result against the video and could not read the video, it can try that result again after 60 hours, at most 3 times in 30 days.

A failed download is tried again at the next search when the cause can pass: a timeout, a server error, a host name that did not resolve, a redirect loop or a redirect to a host name that is not valid. A download the site answered as gone, or redirected to plain HTTP or to a local or private address, counts as tried.

An upgrade replaces a subtitle subflux downloaded automatically when a strictly better one appears:

- a higher fit class, within `search.upgrade_window_days` of the download or of the search that found another video in the file's place, 7 days by default;
- a human-made subtitle over a machine translation, at any age;
- the exact language over a close variety;
- a subtitle with verified timing over one saved as "Timing unverified".

With `search.upgrades` set to `false` it replaces none by itself. Only a subtitle that no longer fits, such as after another video took the place of its own, is still looked for again.

A subtitle you uploaded, or downloaded by hand to stay, one whose timing you set yourself, a locked one and a file subflux did not write are never replaced.

## Languages

Four things can say which subtitle languages a video gets, and the first that applies decides alone: the languages of the title itself, a rule for one of its tags in Sonarr or Radarr, a rule for its audio, and the default.

Rules for the audio are keyed on the audio track. You map each detected audio language to the subtitle languages you want. Japanese audio can get different subtitles than English audio, for example. Each target can ask for the `standard`, `forced` or `hi` variant. A site can be set to some of your languages, and is then asked for no other. A hearing-impaired subtitle the video already has counts as having the language, unless the target says `hi_counts: false` or asks for `hi` itself. Each target can also have its own minimum fit in `search.min_fit_by_target`. The default covers files that no rule fits.

A rule for a tag applies to every episode of a tagged series and to a tagged movie. When two sources list the same title, the tags of both count, also while one of them is switched off. subflux reads the tags with the library, so a new tag in Sonarr or Radarr counts after the next scan.

One series or movie can have languages of its own, for example French as well for a children's series. They count alone: no rule and no default adds to them. `library.set_languages` sets them, an empty list asks for no subtitle at all, and `library.reset_languages` gives the title back to the rules. They stay with the title when its ID is corrected, and while no source lists it. `library.item.get` says in `wanted_by` what decided: `title`, `tag`, `audio` or `default`, and `tag_labels` lists the tags of the title.

A video needs no subtitle when every audio track in it is marked as having no speech, with the language code `zxx`. subflux does not count such a video as missing one, and searches for it only when you ask.

## Episode numbering

Searches use each episode's season and episode in the numbering of the id its source keys the series by, such as TVDB's for a series keyed by its TVDB id, and its absolute number. A subtitle site that takes season and episode numbers is asked only in TVDB's numbering, the one those sites use, so a series numbered in another scheme is searched only on sites that need no numbers. A subtitle found by an id other than the one the source keys the item by is written automatically only when the site's title for it matches; otherwise it is offered in manual search. For a TVDB-keyed series, TVDB's episode list, read from Sonarr's metadata service, also gives subflux the episode titles and the places of each episode in the show's other orders, such as the DVD order. A subtitle, or a member of a season pack, numbered in another order is matched by its episode title. A pack whose members carry numbers and no titles, on a show with more than one order, is checked against the video's timing: a member whose timing does not fit is refused, and with no subtitle track in the video to time against, the pack is refused. An archive holding one subtitle is read as that single subtitle, never as a season pack. A subtitle whose name states more episodes than the video holds is not saved by itself. Neither is one whose number means another episode in another order of the show, or whose name is that of another show, unless its timing was verified against the video. The same number in the same release as the video is no such case. Files that carry only a number (`01.srt`) belong to the season their folder names, such as `Season 2` or `S02`. When two folders name no season and hold the same number, their files are compared with the video's own subtitle track. The archive of a season is kept in memory for up to an hour, so its other episodes usually cost no further download. A member whose file name or folder gives it another language, script or country (`Film.fr.srt` in an archive the site labelled English) is never delivered under the language asked.

An archive for a film can hold several films, one file per disc or several releases. subflux takes the file whose name or folder gives the film's title and year. In an automatic search it passes over a file for a year more than one away from the film's, a file for the commentary, and a file for one disc of the film (`CD1`), unless the video is that disc. Files that their names do not tell apart are compared with the video's own subtitle track. When that settles nothing, subflux saves one only if every file left names the film and its year. Otherwise it saves none, and the archive stays available in manual search.

A series its source lists in another order gets its key numbers from the catalogue's list of that order: TVDB's episode list for a TVDB-keyed series, and for a TMDB-keyed series TMDB's episode group, read with the TMDB token in subflux's settings (`metadata.tmdb_token`). Without a token, a TMDB-keyed series in an episode group has its episodes listed as unidentified. A list subflux read earlier still places the series while the source's numbering agrees with it. While no such list places the series, subflux keeps everything it holds for it and goes on with each episode that its source still shows with the same number and the same file. A new episode, or one whose number or file has changed, waits: subflux searches nothing and saves nothing for it, because it could be another episode by now. The condition `series_order` names the series. You can still time or delete a subtitle that is there. The next scan that reads the list picks up the episodes that waited. A series whose every episode carries an exclude tag is not held this way: subflux keeps what it stores for it, lists its episodes as excluded and raises no alert for it. An episode added to such a series while its order cannot be read is listed by the next full scan that reads the order. Only the series' own order decides this: when the catalogue fails to answer a different order of the same series, subflux places the series from its own order and asks for the other one again at the next scan. An order the catalogue does not list leaves the series' episodes unidentified.

Some episodes are in a DVD order, or another order TVDB has, and not in its ordinary list. subflux keeps such an episode under TVDB's own ID of it and searches for it like any other. Sites are asked for its number in that order, which can be another episode's in the ordinary order. So a result is taken automatically only when it names the episode's title, when it is of the same release as the video, or when its timing is verified against the video. Manual search offers the others too, and says `identity_unconfirmed` where a site lists a result under another episode. When a video holds such an episode and one of the ordinary list, such as the two halves of a pilot, the ordinary one alone decides which subtitles fit. In the API such an episode has no `numbering`, and `source_numbering` is how Sonarr shows it.

AnimeTosho and TsukiHime find an anime episode by its AniDB episode, read from [animap](https://github.com/cplieger/animap)'s anime map. The map places an episode of a series keyed by its TVDB ID in TVDB's official order, or by its TMDB ID in TMDB's default order, and a movie by its TMDB ID when the map links it to regular episode 1 of an anime and places no later regular episode of it. A TMDB TV lookup needs a map in animap's format version 3 that places the episode. When AnimeTosho or TsukiHime checks a file named with a season marker such as `S01E05` for a TMDB-keyed series, the marker numbers as TVDB does: the file is placed when the map puts the episode on that episode of the series' TVDB ID, ruled out when the map puts it only on other episodes of that ID, and otherwise offered in manual search at most. A placement animap marks as a default, on a TVDB episode where another anime is stated, does not count. A single file either site lists for the AniDB episode is placed by that listing. subflux downloads the map from GitHub on the first AnimeTosho or TsukiHime search, and checks for a newer release when a search finds the copy it holds 6 hours old. subflux takes only a release that a workflow in animap's repository made, and refuses one uploaded by hand or with a personal token. A download cut by a dropped connection or a GitHub server error is tried up to three times. A failed or refused release keeps that copy, waits 30 minutes before the next check and never counts against either site. When the map cannot be downloaded at all, or has not refreshed for 24 hours, an alert says so. With no map, AnimeTosho searches by title for a movie or a TVDB-numbered episode that has a title, and TsukiHime is skipped.

## When an id changes or is shared

subflux keys each series and movie by the id its source gives it. When a series or movie loses that id, its subtitles, locks and download history wait until the id returns or the series leaves the source. When another source still reports that id, the locks and history go to it instead. The subtitles subflux wrote stay with their video file. When a series leaves its source, its download history stays and the subtitle files stay on disk.

When the id changes, or an episode is renumbered, and the source still reports the same episode or movie at the same video file, its locks, history and subtitles move to the new id. Locks and history stay under the old id when another series or movie holds the new id, when two episodes would move to one id, or while another source still reports the old id. The subtitles subflux wrote follow the video file either way. A video file replaced by one with another name keeps the episode's locks and history but not the subtitles subflux wrote for the old file.

When the source renames a video file and the subtitles beside it, subflux keeps managing the subtitles it wrote under their new names. A managed subtitle renamed or copied any other way is followed when exactly one file beside the video has its content. While two such files could be it, subflux cannot tell which one is its own. It then looks after neither and keeps the subtitle under its old name, until you say which one it is, or remove one of them. In the API, `library.item.get` lists such a subtitle in `unclear`, and `files.choose` names its file, or says that all of them are yours. It also stays under its old name while subflux cannot read a candidate or is still writing beside the video. While the episode waits for its id or for its catalogue to answer, the renamed subtitle keeps its old name and is not listed until it can follow.

When two series, or two movies, of one source give the same id, subflux writes nothing for any of them and lists their episodes as unidentified until only one of them keeps the id. The one left gets its locks, history and subtitles back, also while its catalogue cannot be read. When a source lists two files for one episode or movie, each file gets subtitles of its own.

Two sources can list the same video file, and subflux handles it once. When they call that file different episodes or movies, subflux cannot tell which one is right. It then writes nothing for the file, and `library.unidentified` lists it under both sources with the reason `sources_disagree`. That often means that one of the sources points at a wrong folder.

## Embedded subtitles

Coverage counts the text and picture-based subtitle tracks already inside the video: SRT, ASS, PGS, VobSub and DVB. `embedded_subtitles.ignore_codecs` decides which formats do not count as a usable subtitle. PGS and VobSub tracks are ignored by default, so a picture-based track does not stop the search for a text one. Ignored tracks still show in coverage.

## Backing off

When a site answers that it has nothing for an episode in a language, automatic searches do not ask it again for that episode and language for 7 days. Each further empty answer doubles the wait. No wait is longer than `search.longest_wait_days`, 90 days by default. Once you save a shorter one, no site is left alone for longer than that from then on. The next full scan asks those whose wait is over. Once 3 other episodes of a season are waiting on a site, the season's other episodes stop asking it too, except a new one. A site that finds something ends the wait, and so does another video file for the episode or film. `library.item.get` lists in `waits` which site is asked again when.

New episodes and films are asked for more often, because most subtitles appear in the first days. For 3 weeks after the air date, a site with nothing is asked again after 6 hours and then once a day. For an episode without an air date and for a film, the 3 weeks begin when the video file was written. A film that came out before last year is never new.

A site that has nothing better than a subtitle already saved is asked again in the next full scan, at most once a day, while `search.upgrade_window_days` lasts. This applies when only a better fit is looked for. A machine translation, a close variety or a subtitle with unverified timing follows the longer waits above.

A site that fails 5 times within 10 minutes, by timing out, refusing the connection or answering with a server error, rests from automatic searches for an hour. Manual searches still ask it, and `sites.resume` ends the rest at once. A rate-limit answer pauses the search or the download that hit it for as long as the site's `Retry-After` header says, or 10 minutes, and at most 24 hours. YIFY Subtitles, SubX, TVsubtitles.net and MovieSubtitles.org, the four sites read without an API, are paused whole instead: a 403, 429 or 503 answer to a search, a download or the connection test pauses that site's searches, downloads and connection test for at least an hour, longer when `Retry-After` says so, and at most 24 hours. A `robots.txt` that answers with a server error or cannot be reached holds that host for an hour: searches, downloads and the connection test send it nothing, under any API key, and saving settings keeps the hold unless the save removes the site. A restart clears it. A 429 answer to `robots.txt` pauses the whole site like any other 429.

## How the sites are read

Every site but four is read through its official API or its published feed. YIFY Subtitles, TVsubtitles.net and MovieSubtitles.org have no API, and SubX serves the subtitles of Subdivx, which has none. subflux reads these four sparingly:

- it follows each host's `robots.txt`,
- it sends at most four requests for a search or a download,
- it waits at least 10 seconds between automatic requests.

## Manual downloads and locks

A download you pick by hand, or a subtitle file you upload, is saved as a numbered file next to the automatic one, for example `movie.fr.1.srt`, and locks that item's language and variant from automation. It is always saved, also when the timing check says that it is for another cut of the video. It then has the best timing subflux found, and `different_cut` stands in its timing's `verdict`, so you can see that it may not fit. Of an archive in which no file fits, subflux saves the one that fits best. A lock ends once subflux has looked at the video and its folder and finds no subtitle left that it protects, such as after you deleted the file or the source replaced the video. You can also release it with the call `instances.set_lock`. It stays while the source does not list the video.

To take a subtitle only until a better one is there, such as on the day an episode airs, send `"keep_looking": true` with `candidates.download`. It then counts as one subflux found itself: it takes the place of the automatic file, locks nothing, and is replaced by one that fits better. This works for a result with `automatic` true, and not for a language that is locked. To get rid of a bad subtitle for good, use `files.never_again` instead.

When a subtitle is no good, `files.never_again` deletes it and has no search take it again for that episode or movie, also after the video was replaced. subflux looks for another one at once. A plain delete does not do that: the same subtitle can come back once a try is forgotten, after 30 days. `library.item.get` lists what is thrown out in `never_again`, and `library.take_again` takes it back. You can still pick such a subtitle by hand.

Some programs write a language into a file name in a way that Plex or Jellyfin reads as another one or as none, such as `movie.pob.srt` for Brazilian Portuguese. subflux reads them all, and shows a `better_name` for such a file. `files.correct_name` gives the file that name, `movie.pt-BR.srt`, and never replaces another file. subflux does not do that by itself, because the program that wrote the file may then fetch it again.

## Timing

Downloaded subtitles rarely match your exact file, so subflux re-times each download before it reaches the disk. The alignment builds on [alass](https://github.com/kaegi/alass):

- It compares the download's dialogue with a text subtitle track inside the video, which may be in another language, and finds the offset and any frame-rate difference between them. When that track cannot be read or holds too few lines, it can try one more text track.
- Audio timing compares a voice-activity detector's output with the subtitle's dialogue. The detector is ported from WebRTC and re-tuned for film audio. It runs only when `timing.audio_fallback` is on and the subtitle tracks cannot verify the timing, in a search by itself only for the result it is about to save, or one whose name leaves doubt.

A timing subflux is confident of is applied and marked verified. In a search by itself, a download that fits the video's track too poorly to be the same cut is refused, and the search moves to the next result. One that fits a little better, but not well enough to verify, is kept while the next results are tried. When none of them verifies, the first is saved as it arrived and marked "Timing unverified". The same happens when the video has no usable subtitle track and audio timing is off. Audio timing and an offset of your own are always available through the API.

Downloads matched by file hash or from the same release skip timing, because their timing is already right. Forced subtitles skip it too, because they have too few lines to align. `timing.sync` turns timing off for every download.

A new release can take the place of a video under the same file name. The next search then measures the subtitle subflux saved for the old video against the new one. A subtitle that fits is saved again with the right timing. When it is of another cut, or nothing confirms its timing, the file stays as it is, is marked "Timing unverified" and can be replaced by a better one. That is so for a forced subtitle, and with timing switched off, too. Where nothing in the video can be measured, a subtitle of the same release counts as fitting. subflux tells another video by its size in bytes, so a file you copy or move keeps its subtitles as they are. A subtitle you picked to stay, uploaded, timed or locked is not touched. You can time it again with `files.sync`.

## Clean-up

subflux leaves the text of a subtitle as the site sent it. Only its encoding changes at first, and in an SRT file escaped letters such as `caf&eacute;`: a file is converted to UTF-8 from the encoding subflux detects, with the subtitle's language as a hint, and a byte order mark is dropped. A file in an encoding subflux cannot name keeps its bytes unchanged. Removing HTML tags, extra whitespace, empty entries or hearing-impaired annotations, and standard line endings, are steps you switch on one by one in the [`post_processing` section](configuration.md#clean-up-of-subtitles).

When subflux saves or removes a series' or movie's subtitle files, it asks its source to rescan it. The source then shows the current files. When the source cannot be reached, subflux sends the rescan once it answers again.

## The API

Everything subflux does can be seen and done through its API, by a script or by a person. This version has no web page. It returns in a later version, on top of the same calls. The [API reference](api-reference.md) lists them, such as:

- `library.items` for every show and movie with what it has and what it lacks in each language,
- `library.search` to search a season or a whole series at once,
- `instances.candidates` to search every site for one video, with the fit class of each result and why subflux would not take it by itself,
- `candidates.download` to take one of those results,
- `files.sync` and `files.timing.save` to correct the timing of a file,
- `history.list` for every download and search, by a word, a language, a site and more, with what each new subtitle took the place of,
- `history.fetch_again` to get a subtitle of the history back, also one that a better one has replaced. Its site sends it once more,
- `history.days` for how many subtitles came on each day and from each site,
- `lists.live` to hear at once when a list has changed. It is one open connection for all lists. `lists.now` says the same once.

## Rejected credentials

When a site rejects its credentials, such as a wrong password, passkey or API key, subflux stops calling it instead of retrying until the site locks the account. The first rejection pauses the site for 5 minutes and the second for 30 minutes. Each pause ends with one test request, and the third rejection disables the site.

A disabled site raises an alert in `status.get` that stays until it is cleared, logs one ERROR line, sets `subflux_site_health{site,health="disabled"}` to 1 and fires the `SubfluxSiteUnusable` alert rule after 65 minutes. The disable survives a restart, and nothing turns the site back on by itself. Two things do:

- Save the site with different credentials.
- Test the site, as [Subtitle sites](configuration.md#subtitle-sites) shows. A pass with the stored credentials turns the site back on. Others have to be saved first.

Switching the site off clears its alert, and switching it back on with the same credentials disables it again. A rate-limit answer is not a rejection. It pauses only the operation that hit it, a search or a download, for as long as the site's `Retry-After` header says, or 10 minutes. YIFY Subtitles, SubX, TVsubtitles.net and MovieSubtitles.org pause whole, as [Backing off](#backing-off) says.

A key that Sonarr, Radarr, Plex or Jellyfin rejects is treated the same: 5 minutes, 30 minutes, then never again by itself, also after a restart. While a source or a media server waits, its condition has the time of the next try in `retry_at`. Saving or testing the connection sends the key again at once. A subtitle that a server should hear of waits meanwhile. Only a `401` counts as a rejected key: with a `403` the server denies one call.

Saving settings restarts search with them. A search in progress stops and runs again under the new settings. A manual download in progress ends as interrupted, so start it again.

## Media folders that cannot be written

subflux saves subtitles next to the media, so it needs to write there. It finds out in two ways:

- **A whole media root.** Every 5 minutes subflux looks whether it can be read. At its start and after a failed save it also writes and deletes a small hidden file in it. A root that refuses counts as unavailable, as the next section says.
- **One folder of it.** When a folder refuses a subtitle while the rest of its root takes files, or its disk is full, subflux remembers that folder. It writes a small hidden file into it every 5 minutes until that works, on a full disk one as large as the refused subtitle. Nothing else ends the refusal but a subtitle that was saved there.

While a folder refuses, subflux searches nothing by itself for the videos in it, so no download is wasted. You can still search by hand. `status.get` shows the condition `media_folder`, which names the folder, says why, and how many more there are. The log has one ERROR line for each folder, and the `SubfluxMediaUnwritable` alert rule fires after 5 minutes. Once the folder takes files again, the condition ends and its videos are searched.

subflux never changes file or folder permissions. New subtitle files get the permissions your share's umask and ACLs give them.

## Missing and unmounted media

A video counts as deleted only when it is missing from a media root that is present, readable and not empty. An unmounted share usually looks like an empty root. If the root is missing or empty, or a file check fails or takes over 10 seconds, subflux keeps the subtitle records and manual locks. It also holds new imports there, shows an alert and checks again every 5 minutes. The alert names the root by a short id, eight hex digits derived from its path, such as `3f2a9c1b`, not by its path. The log line `media_root.folder.unavailable` adds the source setting the root comes from, such as `sonarr path mapping 2`. The `SubfluxMediaUnavailable` alert rule fires once that has lasted 5 minutes.

The condition `media_root` says in its `reason` what subflux has found:

| Reason | What it means |
| --- | --- |
| `not_mounted` | subflux has no such folder. Mount it, or correct the path mapping of its source |
| `missing` | the share is mounted, and the folder is not in it, although a source lists videos there |
| `empty` | the folder is empty, although a source lists videos in it, so the share is likely not mounted |
| `full` | its disk has no room |
| `denied` | subflux may not read it or write to it |
| `silent` | it gave no answer for 10 seconds, such as a share that hangs |
| `failed` | something else, which the log line names |

A folder that is empty or missing and in which no source lists a video is a new library, or one that Sonarr still names and nobody uses. subflux waits for its first video and shows nothing.

Give each mounted share its own media root, as its own root folder in the source's app or its own `sources[].path_mappings` entry, so an unmounted one shows up as an empty root.

## Resource use

subflux is one static Go program with no Python and no runtime dependencies, on a distroless base image. Source answers are fetched in full and then processed, worker pools have fixed sizes and media files are read as a stream. The largest answer measured, 4,360 movies, decodes to 24 MB.

The bundled FFmpeg is about 5 MB, plus about 2 MB for ffprobe. It holds decoders for the common video and audio codecs and for SRT, ASS, MOV text, WebVTT, PGS, DVD and DVB subtitles, one x264 encoder for the 360p preview, and no network support. It detects tracks, extracts subtitles and audio and streams the preview.

Your library, the locks, the history and the settings are in one SQLite database in `/data/sqlite-live`, and the accounts are in a second one beside it. The posters your media sources have of their titles are kept in `/data/posters`, up to 256 MB of them. You can delete that folder while subflux is stopped. A write is safe on disk once it returns. The `backup` section makes scheduled copies of the library database. [Database maintenance](database-maintenance.md) says more about both.

## Limits

- Sites behind Cloudflare protection, such as subf2m, AvistaZ and CinemaZ, are not supported.
- An AnimeTosho or TsukiHime result is placed on an episode by animap's anime map, so a wrong or missing mapping there gives a wrong or missing subtitle. You can report one in the [animap repository](https://github.com/cplieger/animap).
