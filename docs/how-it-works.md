# How subflux works

For who wants to know why subflux took a subtitle, or did not.

## Where it looks

Radarr says which films there are, Sonarr which series. subflux reads the whole list every six hours, and every 30 seconds what the history says is new. It then looks at the folder of each video itself, since Radarr does not know about subtitles, and into the video, for the tracks it holds. What it learned from inside a video is kept until the video changes.

A film is known by its TMDB number, a series by its TVDB number and its episodes by the order in which they were first shown. The history and the locks belong to that number, so they stay when the film gets another folder, leaves Radarr for a while, or comes from a second Radarr. Each video file has its own subtitles: two versions of one film are searched for and timed apart.

## What is missing

The setting `languages` says what every video should have, and by rules something else for films in one original language: a French film may need no subtitles. A film whose sound says that nobody speaks in it (`zxx`) needs none. For each language you choose the kinds:

- **plain:** all that is said.
- **sdh:** for the deaf and hard of hearing, with the sounds.
- **forced:** only the few lines in another language than the rest.

A file beside the video counts, whoever wrote it, and a track inside it does too. Tracks that are pictures, as from discs, do not count unless you say so, since many players show them badly.

A video can be in a state in which nothing is said of it: nobody looked yet (`not_looked`), its folder is not there (`away`), Radarr lists it and it is gone (`gone`), nobody could look into it (`tracks_unknown`), or another video has the same name but for the ending, so that no subtitle can be for one of them alone (`shared`). Nothing is searched then, and nothing is called missing.

## How it chooses

Every site that has the language is asked at the same time. An offer is refused when it names another film, when its year is more than one off, or when it says it is of another kind. What is left is put in order:

1. the language itself before a close form of it, such as that of another country
2. a person's work before a machine's
3. the nearest release: made for this very file, by the same group, from the same kind of source, or nothing known

Some offers are only shown to a person and never taken by the app itself. The word says why: `unconfirmed`, the site cannot say for certain that it is for this film; `other_form`, a close form of the language while you want exactly yours; `other_cut`, for another cut of the film; `before_release`, for a recording from a cinema; `release_too_far`, further away than your setting `search.nearest` allows; `part_only`, for a part of the video or for more than it.

At most three subtitles are fetched for one gap in one search. Each is written down before it is asked for, so none is paid for twice, not even when the app is stopped in the middle.

## Episodes

A site is asked for an episode by its number in the order in which the series was first shown. Others count differently, such as the discs, so a number alone is not always proof:

- A name with the title of another episode is refused, whatever its number says, and one with the right title is taken.
- **Which numbers are in doubt** is asked of SkyHook, the service Sonarr has its lists from: once for each series that is searched for, and again after two months or for a new episode. A number that means another episode in another order of TheTVDB is no proof.
- A number is trusted when your video's own release has the same. Else, and when the name is that of another series or its title and number contradict each other, the subtitle is compared with a text track in the video. Without such a track it is not saved (`not_certain`).
- **A whole season in one archive:** subflux takes the file with the title of the episode. Without titles it goes by the numbers, if the archive holds just the episodes that were shown of that season. A person who chose the archive needs only the number. It is fetched once for all episodes you search within the hour.
- **Two episodes in one video:** a subtitle for one of them is only shown to a person (`part_only`), and so is one for more episodes than your video holds.
- **Anime** is numbered in ways of its own. For AnimeTosho and TsukiHime subflux reads the map of the [animap](https://github.com/cplieger/animap) project, which says which episode there is which one of TheTVDB. A subtitle for two episodes in one is only shown to a person. Where the map only takes it for granted that the numbers match, the name counts as with any other site.
- **Specials** in an archive are found by their title only, since every list numbers them in its own way.

## Timing

A subtitle for another release often comes some seconds early or late, or runs slowly apart. subflux compares when somebody speaks by the subtitle with when somebody speaks by a text track in the video, in another language than its own, and moves or stretches it. If the two differ in a way that no single move repairs, it was made for another cut and is refused. Where the video has no such track, the subtitle is saved as it came and marked `doubtful`; with the setting `search.sound` subflux listens to the film instead, which takes minutes.

A subtitle for the very same release is not timed: it fits.

## Saving

The file is written under a hidden name first and gets its real one in one step, so a player never sees half of it. The name is that of the video with the language, as Plex and Jellyfin read it: `Film (1999).fr.srt`, `Film (1999).fr.sdh.srt`. If somebody else's file has that name, the next free number is added.

- subflux only replaces or deletes a file that still has the content it wrote.
- Nothing outside of the media folders in the settings is touched, also not through a link.
- When the disk is away or full, the save is written down with its text and done later.
- You removed or changed one of its files: subflux forgets it, and says so in the history. You renamed it: it knows it again by its content.

Each Plex and Jellyfin in the setting `servers` is told of every subtitle that was saved, timed or deleted, and shows it without a scan of the library. One that is away is told later.

A subtitle you chose, uploaded or timed by hand is locked. The language is then left alone until you free it with `titles.lock`.

## Limits

- A series that Sonarr 5 numbers in another order, such as that of the DVDs, is listed under the numbers with which it was first shown. If nobody can say those, it rests, and `sources.list` names it under `not_placed`.
- `.sub` files count as subtitles, but are neither timed nor read: they are half of a pair.
- Found subtitles are not replaced later by a better one.
- A video that is a link to a place outside of the media folders cannot be read.
