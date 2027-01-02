# Configuration

This page lists every setting of subflux with its default and its limits, the container's variables and the command line. It is for readers who want to change more than [Set up subflux with commands](setup.md) does.

## Where settings live

subflux keeps its settings in its own database under `/data`. No settings file is read. You change them through the API, until the web page returns. Each setting belongs to a section, and a section is always saved whole.

The examples use the short commands from [Prepare the shell](setup.md#1-prepare-the-shell). Read a section, change the values you want, and send back everything that stands in `value`:

```bash
api "$url/settings/scan"
save settings/scan <<<'{"value": {"change_interval_ms": 60000, "whole_interval_ms": 86400000, "hour": 3, "new_at_hour": false}}'
```

- A save that is accepted takes effect within moments, with no restart. subflux puts it to work in the background, and logs what it could not and tries that again.
- A save that is refused changes nothing, and names each field that is wrong.
- `save` replaces what stands there at that moment, also a change that somebody else has made since you read it. A script of your own can prevent that: send the `tag` you have read in `If-Match`, and the save is refused with `stale_version` when there is a newer one.
- Every field has to be sent. A field that is sent empty is empty then.
- Names that end in `_ms` are milliseconds. One hour is `3600000` and one day is `86400000`.

Passwords and keys go into `secrets`, beside `value`. Read them into a variable first, as [step 5 of the setup](setup.md#5-add-sonarr-or-radarr) does, so they do not stay in the history of your shell. No call ever shows one again. The answer says `usable`, `not_set`, or `again` when you have to type it once more. A secret you leave out of a save stays, and `"clear": ["api_key"]` removes one.

Three more calls help with everything at once:

- `api "$url/settings/changes"` lists who changed which field and when, without the values.
- `api "$url/settings/export" > settings.json` writes everything you have set up to a file, without a password or a key. How people sign in, how subflux is reached, the backups and the log are not in it.
- `api --json @settings.json "$url/settings/import"` takes such a file in, all of it or nothing. The sections of the file replace those of today. A media source or a media server that is there already stays as it is, and a new one waits for its key. The same file sent to `$url/settings/import/check` changes nothing and answers what the import would change and delete.

After an update, a stored value that the new version no longer takes raises the `settings_invalid` condition, which names the section. subflux uses the defaults for that section until you save it again. While that is one of `languages`, `search`, `timing`, `post_processing` and `embedded_subtitles`, it searches nothing by itself, since a default can be what you had switched off. A search you start goes on.

## General

`settings/general` holds what every part of subflux goes by.

| Field | Default | Description |
| --- | --- | --- |
| `time_zone` | empty | The time zone that the hours of the nightly [backup](#backups) and of the [full scan](#scan) are in, by its name, such as `Europe/Paris`. While it is empty, the container's clock counts, which follows the variable `TZ` and is in UTC without it. The log is always in UTC |

## Languages

`settings/languages` says which subtitles you want. Until it names a language, only the titles that have [languages of their own](#languages-of-a-single-title) are searched.

| Field | Default | Description |
| --- | --- | --- |
| `default[]` | `[]` | What to fetch for a title that no rule matches, at most 16 entries |
| `default[].tag` | required | The language, such as `en`, `pt-BR` or `zh-Hant` |
| `default[].variants` | required | Which versions to fetch, one or more of `standard`, `hi` for hearing-impaired, and `forced` |
| `default[].hi_counts` | required | Whether a hearing-impaired subtitle the video already has counts as the standard one. An entry that lists both `standard` and `hi` always asks for both |
| `tagged[]` | `[]` | What to fetch for a title with a tag in Sonarr or Radarr, whatever its audio, at most 64 rules. The first rule in the list that fits wins |
| `tagged[].label` | required | The tag, such as `kids`. Upper and lower case count the same |
| `tagged[].targets[]` | required | As `default[]`. An empty list fetches nothing for a title with that tag |
| `rules[]` | `[]` | What to fetch depending on the audio, at most 64 rules |
| `rules[].audio` | required | The language of the audio, such as `ja`. subflux tries the original language of the title first, then each audio track, and the closest rule wins |
| `rules[].targets[]` | required | As `default[]`. An empty list fetches nothing for that audio |
| `close_varieties` | `false` | Take a close variety when the exact one is missing, such as `pt-PT` for `pt-BR` |

This asks for English and French, for Japanese audio only English with the signs translated, and for everything tagged `kids` only French:

```bash
save settings/languages <<'END'
{"value": {
  "default": [
    {"tag": "en", "variants": ["standard"], "hi_counts": true},
    {"tag": "fr", "variants": ["standard"], "hi_counts": true}
  ],
  "tagged": [
    {"label": "kids", "targets": [{"tag": "fr", "variants": ["standard"], "hi_counts": true}]}
  ],
  "rules": [
    {"audio": "ja", "targets": [{"tag": "en", "variants": ["standard", "forced"], "hi_counts": true}]}
  ],
  "close_varieties": false
}}
END
```

All lists together can name 32 languages. Write each one in its standard form: `en`, not `eng`. Chinese names its script, `zh-Hans` or `zh-Hant`, and Latin American Spanish is `es-419`.

For Brazilian Portuguese, subflux writes `movie.pt-BR.srt`, which Plex reads. Subtitle files that other tools have named still count. `movie.pb.srt` and `movie.pob.srt` read as `pt-BR`, and `movie.cht.srt` as `zh-Hant`.

### Languages of a single title

To ask for other languages for one series or movie alone, send them to that title. This asks for English and French for one series, whatever the rules say:

```bash
api --json @- "$url/library/roots/tvdb-81189/set-languages" <<'END'
{"languages": [
  {"tag": "en", "variants": ["standard"], "hi_counts": true},
  {"tag": "fr", "variants": ["standard"], "hi_counts": true}
]}
END
```

This gives it back to the rules:

```bash
api -X POST "$url/library/roots/tvdb-81189/reset-languages"
```

## Sources

A source is a Sonarr or a Radarr whose library subflux reads. There can be 16. `api "$url/sources"` lists them, and `api "$url/sources/tv"` shows how one is set up.

| Field | Default | Description |
| --- | --- | --- |
| `id` | required | A name for it, 1 to 32 lowercase letters, digits and `-`. Alerts and metrics use it, and it stays as it is |
| `type` | required | `sonarr` or `radarr` |
| `url` | required | The address at which subflux reaches it |
| `api_key` | required | The key from the General page of that app's Settings |
| `public_url` | _(unset)_ | The address at which your browser opens it, for links |
| `enabled` | required | `false` stops the reading and keeps the entry |
| `path_mappings[]` | required | Up to 32 pairs of `from` and `to`, for media that has another path in subflux than in that app. `[]` when the paths are the same |
| `exclude_tags[]` | `["no-subflux"]` | Up to 32 tags. subflux leaves out every show and film that carries one |

Try a source with `sources/test` and add it with a `POST` to `sources`, as [step 5 of the setup](setup.md#5-add-sonarr-or-radarr) shows. To change one, send all its fields but `id`. They do not stand under `value` here:

```bash
save sources/tv <<'END'
{"type": "sonarr", "url": "http://192.0.2.10:8989", "enabled": true,
 "path_mappings": [{"from": "/tv", "to": "/media/tv"}]}
END
```

Without an `api_key` the stored one stays, also for a new address. This removes a source, and its subtitles stay on the disk:

```bash
api -X DELETE -H "If-Match: \"$(tag sources/tv)\"" "$url/sources/tv"
```

**Change the address and the paths in two saves, not in one.** Another address can mean another installation, so subflux reads the source whole again, and writes nothing for a title before the source has named it again or told that it is the same installation. With both changed at once it could not tell its own subtitles from yours, so such a save is refused with `address_first`. Wait between the two: `api "$url/sources/tv"` shows `read_whole_at` again once subflux has read the source.

### Media folders

subflux writes subtitles only under each mapping's `to`, or, with no mappings, under the root folders of the app. Each of them is one media root. subflux checks that it is mounted before it writes there, and pauses that root alone when it is not.

When one root folder holds several shares that are mounted separately, give each share a mapping of its own with the same path on both sides. An unmounted share then pauses only its own folder:

```json
"path_mappings": [
  {"from": "/media/tv", "to": "/media/tv"},
  {"from": "/media/anime", "to": "/media/anime"}
]
```

With no mappings, a root folder you add in the app is used within about 5 minutes.

## Media servers

Plex does not notice a new subtitle by itself, and Jellyfin only when it reads its library again, every 12 hours unless you changed that. Once you add it here, subflux asks it to look again at each video it saves a subtitle for. While it is away, its videos wait, also through a restart of subflux. There can be 8.

`media-servers` works as `sources` does, with `test`, the `POST` to add one, `save` and `DELETE`. The fields are `id`, `type` with `plex` or `jellyfin`, `url`, `api_key`, `enabled` and `path_mappings[]`. For Plex, `api_key` is the [Plex token](https://support.plex.tv/articles/204059436-finding-an-authentication-token-x-plex-token/). In a mapping, `from` is the path in the media server and `to` the one in subflux. The `url` can be the address that your browser shows on the page of the server itself.

subflux matches the folders of the server with its own by their names. A folder of the server that it cannot match, such as one for home videos, raises the condition `media_server` with the state `unusable`, because a video of yours could lie in it. subflux still tells the server about the subtitles in every folder that does match. To end the condition, write a mapping for every folder that holds your videos: once there is one mapping, subflux matches no folder of this server by its name any more.

## Subtitle sites

Every site is off until you switch it on with `save sites/<name>`. `api "$url/sites"` lists them all with how they are doing.

| Site | Name | What it has | What it asks for |
| --- | --- | --- | --- |
| OpenSubtitles | `opensubtitles` | Movies and TV | `username`, and the secrets `password` and `api_key`, a key from opensubtitles.com/consumers |
| Gestdown | `gestdown` | TV, from Addic7ed | nothing |
| SubSource | `subsource` | Movies and TV | the secret `api_key`, from subsource.net |
| SubDL | `subdl` | Movies and TV | the secret `api_key`, from subdl.com |
| BetaSeries | `betaseries` | TV in English and French | the secret `api_key`, from betaseries.com/en/account/api |
| AnimeTosho | `animetosho` | Anime, from the releases it indexes | nothing |
| YIFY Subtitles | `yifysubtitles` | Movies | nothing |
| HDBits | `hdbits` | Torrents of HDBits.org | `username`, and the secret `api_key` with the passkey from your hdbits.org user settings |
| TsukiHime | `tsukihime` | Anime, from the releases it indexes | nothing |
| Jimaku | `jimaku` | Japanese, mostly for Japanese drama and film | the secret `api_key`, from your jimaku.cc account page |
| Subs.ro | `subsro` | Romanian, and some in eight other languages | the secret `api_key`, from your subs.ro account |
| Assrt | `assrt` | Chinese and English | the secret `api_key`, the API token from your assrt.net user panel |
| SubX | `subx` | Spanish, from the Subdivx catalogue | the secret `api_key`, from the API keys of your SubX profile |
| TVsubtitles.net | `tvsubtitles` | TV | nothing |
| MovieSubtitles.org | `moviesubtitles` | Movies | nothing |

| Field | Default | Description |
| --- | --- | --- |
| `enabled` | `false` | Whether subflux searches the site |
| `priority` | `0` | From 0 to 100. Among equally good results, the site with the lower number wins |
| `username` | empty | Your account name, for the two sites that ask for one |
| `languages[]` | `[]` | Ask the site only for these of your languages, such as `["fr"]`, at most 32. Empty asks it for all that it has |
| `options.use_hash` | `true` on OpenSubtitles | Match by the video's file hash, which is exact when OpenSubtitles knows the file |
| `options.include_ai_translated` | `false` | Also take subtitles from OpenSubtitles' own AI translation |
| `options.include_machine_translated` | `false` | Also take older machine-translated uploads |

Only OpenSubtitles has the three options. Send them as `false` for every other site.

Send the same text to `sites/<name>/test` with `api --json @-` to try a site without saving. A test that passes with the stored login also switches a site back on that has refused it before.

## Search

`settings/search` says how good a result has to be and how long subflux looks for a better one.

| Field | Default | Description |
| --- | --- | --- |
| `min_fit` | `other` | The lowest fit class downloaded automatically: `other`, `same_source`, `same_release` or `exact`. [How subflux works](how-it-works.md#search-and-fit) explains each |
| `min_fit_by_target` | `{}` | Another lowest fit for one language, such as `{"ja": "same_release"}`. The language has to be one you asked for |
| `upgrades` | `true` | Whether subflux replaces a subtitle it saved by a better one. With `false` each one stays, unless it no longer fits, such as after another video took the place of its own. A search you start yourself can still replace it, and so can the one after `files.never_again` |
| `upgrade_window_days` | `7` | For how many days after a download a better fitting subtitle replaces it, from 0 to 365. `0` turns this off |
| `longest_wait_days` | `90` | How long subflux leaves a site alone at most when it has had nothing for an episode again and again, from 1 to 365 days. `7` asks each site about once a week, `1` once a day. [Backing off](how-it-works.md#backing-off) has the steps before |
| `scan_delay_ms` | `5000` | The least time between two automatic searches or downloads on one site, from 5 seconds to 10 minutes. YIFY Subtitles, SubX, TVsubtitles.net and MovieSubtitles.org always wait at least 10 seconds |

## Scan

`settings/scan` says how often subflux looks at each source.

| Field | Default | Description |
| --- | --- | --- |
| `change_interval_ms` | `30000` | How often it checks for new, renamed and deleted videos, from 10 seconds to 1 hour |
| `whole_interval_ms` | `86400000` | The time between the end of one full library scan and the start of the next, from 1 hour to 30 days |
| `hour` | `null` | The hour from 0 to 23 at which a full scan begins, in the [time zone](#general) of subflux. `whole_interval_ms` then counts whole days, so `86400000` with `3` scans every night at 3. `null` is for no fixed hour |
| `new_at_hour` | `false` | Whether new downloads wait for that hour too, instead of getting their subtitles soon after they arrive. A search you start runs at once, and so do those of a full scan. With an hour a restart begins no full scan, unless one was missed |

## Timing

`settings/timing` says whether subflux corrects when each line shows.

| Field | Default | Description |
| --- | --- | --- |
| `sync` | `true` | Fit each downloaded subtitle to a subtitle track inside the video |
| `audio_fallback` | `false` | Also try the speech in the video when no track can confirm the timing. It is slower |

## Clean-up of subtitles

`settings/post_processing` says what subflux changes in the text of each file it saves. At first it only converts the encoding and escaped letters, and everything else stays as the site sent it.

| Field | Default | Description |
| --- | --- | --- |
| `strip_hi` | `false` | Remove hearing-impaired notes such as `[music]`, and speaker labels such as `JOHN:` |
| `strip_tags` | `false` | Remove `<i>`, `<b>`, `<u>`, `<s>` and `<font>` tags. Any other tag stays as text |
| `normalize_utf8` | `true` | Convert the text to UTF-8, and in an SRT file escaped letters such as `N&atilde;o` to `Não`. Text in an encoding subflux cannot name stays as it arrived |
| `normalize_line_endings` | `false` | Use the line endings of the SRT standard |
| `clean_whitespace` | `false` | Trim lines and remove empty ones |
| `remove_empty` | `false` | Drop entries that have no text left |

## Subtitles inside a video

`settings/embedded_subtitles` has one field, `ignore_codecs`. It names the formats of subtitle tracks inside a video that do not count, so subflux still downloads a file. The default is `["pgs", "vobsub"]`, the two picture formats. The others are `srt`, `ass`, `ssa`, `webvtt`, `mov_text`, `dvbsub`, `teletext`, `cea608` and `ttml`.

## Episode lists

`settings/metadata` has no value, only the secret `tmdb_token`. It is the API read access token from the API page of your TMDB account. subflux needs it for a show whose episodes your source numbers by a TMDB episode group, such as a DVD order. Without it, the episodes of such a show are listed as unidentified and nothing is searched for them. Sonarr does not report such a group yet, so no show from Sonarr uses the token today.

```bash
read -rsp 'Token from TMDB: ' secret; echo
```

```bash
save settings/metadata <<END
{"value": {}, "secrets": {"tmdb_token": $(json "$secret")}}
END
unset secret
```

The same text sent to `settings/metadata/test` with `api --json @-` tries the token and saves nothing.

## Backups

subflux makes a backup of its databases every night. [Backups](database-maintenance.md#backups) says what is in one, how to choose its folder and how to bring one back. Whoever has the right `settings` can save this section, an API key too. To keep fewer backups than now is for somebody who may manage users and has signed in within the last 10 minutes, since it deletes some.

| Field | Default | Description |
| --- | --- | --- |
| `hour` | `2` | The hour, from 0 to 23, in the time zone of [`general`](#general). A backup that was missed is made after the next start, and one that failed is tried again after 15 minutes |
| `nightly` | `7` | How many nightly backups to keep, from 0 to 1000. With `0`, none is made |
| `by_hand` | `7` | How many backups that people started to keep, from 0 to 1000. With `0`, nobody can start one |
| `by_key` | `3` | How many backups that an API key started to keep, from 0 to 1000. With `0`, no key can start one |

## Log

| Field | Default | Description |
| --- | --- | --- |
| `level` | `info` | `debug`, `info`, `warn` or `error` |
| `format` | `json` | `json` or `text` |

## Sign-in and address

How people sign in and how subflux is reached are three sections of their own: `signin/reach`, `signin/sign_in` and `signin/single_sign_on`. Only an owner who has signed in within the last 10 minutes can save them, and never an API key. [Security](hardening.md#give-subflux-its-address) shows how, and explains what each value opens.

| Field | Default | Description |
| --- | --- | --- |
| `reach`: `address` | empty | The one address people use, such as `https://subflux.example.com`. Passkeys and single sign-on work only there |
| `reach`: `names[]` | `[]` | Further host names subflux answers for, such as `nas.lan`, at most 32. An IP address and `localhost` always work |
| `reach`: `trusted_proxies[]` | `[]` | The address or network of each reverse proxy that reaches port 29312, at most 32 |
| `sign_in`: `idle_ms` | `1800000` | Sign a browser out after this long without use, from 5 minutes to 24 hours |
| `sign_in`: `trusted_idle_ms` | `604800000` | The same for a device its user has called trusted, from 1 hour to 90 days |
| `sign_in`: `check_breached_passwords` | `false` | Refuse a new password that is in a known data breach. When the check cannot be reached, the password is accepted |
| `single_sign_on`: `enabled` | `false` | Let people sign in with an OpenID Connect provider |
| `single_sign_on`: `issuer` | empty | The provider's issuer address, over `https`. subflux follows no redirect from it, so give the final address |
| `single_sign_on`: `client_id` | empty | The client ID that the provider gave subflux. The secret `client_secret` goes with it |
| `single_sign_on`: `provider_name` | empty | The provider's name as people know it, such as `Authelia`, at most 64 characters |
| `single_sign_on`: `allowed_groups[]` | `[]` | Only people whose `groups` claim holds one of these can sign in. Empty lets in everybody who is linked to an account |
| `single_sign_on`: `auto_provision` | `false` | Make an account at a person's first sign-in. It needs `allowed_groups` |
| `single_sign_on`: `ask_hourly` | `true` | Ask the provider once an hour whether somebody who uses subflux is still let in, as [Single sign-on](hardening.md#single-sign-on) describes. Without it an API key goes on after its person is switched off there |

## Environment variables

subflux reads these once at its start.

| Variable | Description | Default |
| --- | --- | --- |
| `DATA_DIR` | The folder inside the container for everything subflux keeps, as a whole path. Mount your folder at the same path | `/data` |
| `KEY_PATH` | The file with the key that encrypts stored passwords and API keys, as a whole path. Set it to keep the key apart from the databases, in a folder of its own that only the container user can open | `/data/keys/subflux.key` |
| `ADMIN_SOCKET` | The socket through which the commands below reach the running subflux, in a folder of its own that only the container user can open | `/data/admin/admin.sock` |
| `LISTEN_ADDR` | The address the HTTPS port listens on. The HTTP port redirects to the same number, so publish it under that number | `:29310` |
| `PLAIN_LISTEN_ADDR` | The address the HTTP port listens on | `:29312` |
| `OPS_LISTEN_ADDR` | The address `/healthz`, `/readyz` and `/metrics` listen on, such as `127.0.0.1:29311` to keep them inside the container | `:29311` |
| `TZ` | The time zone for the hours of the nightly backup and of the full scan, such as `Europe/Paris`, while the setting [`time_zone`](#general) is empty | `UTC` |
| `HTTPS_PROXY` | The proxy for `https` requests, such as `http://proxy.lan:3128`. It cannot read what goes through it | _(unset)_ |
| `HTTP_PROXY` | The proxy for `http` requests. It can read them, with the API keys in them, so name your own servers in `NO_PROXY` | _(unset)_ |
| `NO_PROXY` | Hosts that are reached without the proxy, separated by commas | _(unset)_ |

### Outbound proxy

subflux sends everything it asks for through these proxies: Sonarr, Radarr, Plex, Jellyfin, the subtitle sites, the episode lists and the sign-in checks. With none set, every request goes direct. Each name also works in lowercase, and the lowercase one wins when both have a value.

- A proxy is an `http://`, `https://` or `socks5://` address with a host and an optional port. For one that asks for a login, write `http://user:password@proxy.lan:3128`. subflux never logs that value.
- `NO_PROXY` takes host names, IP addresses and networks such as `192.0.2.0/24`, each with an optional port, or `*` for all. `example.com` also covers its subdomains, and `.example.com` only those. `localhost` always goes direct.
- `socks5h://` is refused. A proxy value that subflux cannot use stops the start, with an error that names the variable and never its value.

## Command line

`subflux help` prints a list of the commands, `subflux help <command>` says what one does, and `subflux version` prints the version. With no arguments, `subflux` runs the server, and `subflux health` is the check that Docker runs.

These commands ask the running subflux. Run each with `docker exec subflux /subflux <command>`, without `--user`, since every other user is refused.

| Command | What it does |
| --- | --- |
| `admin setup-token` | Prints the code for the first account. It works for one day, and every earlier code ends |
| `admin temporary-password <user>` | Prints a password for somebody who cannot sign in. It works once within a day, for [choosing a new password](hardening.md#when-somebody-cannot-sign-in), and ends their sign-ins and API keys. `--keep-keys` leaves the keys. `--reset-second-factor` also deletes their authenticator app, recovery code and passkeys |
| `admin reset-second-factor <user>` | Deletes the authenticator app and the recovery code of somebody who lost them, and signs them out |
| `admin relink-oidc <user>` | Removes the link to an account at the single sign-on provider that is lost, and prints a temporary password. It takes the same two options |
| `admin create-key [<user>] --label <text> --right <name>...` | Prints a new API key of an owner. Name the owner if there are several. [API keys](hardening.md#api-keys-and-their-rights) lists the rights |
| `admin set-address <https://name> [--proxy <address>]` | Saves the `address` of [Give subflux its address](hardening.md#give-subflux-its-address) from the server, for the day nobody can open subflux by the old one, which goes on answering. `none` takes it away. With `--proxy` subflux trusts the reverse proxy at that address too |
| `admin reset-reach` | Empties `names` and `trusted_proxies`, for the day one of them keeps everybody out. The address stays, and the IP address always works |
| `admin new-key` | Makes a new key file, for the day the old one is lost for good. Everything stored under the old key has to be given again, as [When the key file is gone](database-maintenance.md#when-the-key-file-is-gone) says. It refuses while the file is there |
| `admin allowed-hosts <name>,...` | Puts these host names in the place of the ones in `names`, for the day nobody can open subflux to change them there. `none` empties the list. The address stays |
| `admin trusted-proxies <address>,...` | Does the same for the addresses and networks in `trusted_proxies` |
| `admin store-status [--verify]` | Prints the counts and sizes of the library database, as [Looking at the database](database-maintenance.md#looking-at-the-database) describes |
| `admin fingerprint` | Prints the fingerprints of the local root and of the certificate that port 29310 serves |
| `admin stage-root` | Makes a new local root beside the one in use, the first step of [Rotating the root](https.md#rotating-the-root) |
| `admin activate-root <fingerprint>` | Puts that new root in use |

A password, a code or an API key is all that a command prints to the standard output. What to do with it goes to the error output, so a script can write `key=$(docker exec …)`. A refusal says why and changes nothing.

`store check`, `store backup`, `store backups`, `store restore`, `store back`, `store confirm` and `store reset` work while subflux is stopped. [Database maintenance](database-maintenance.md) shows how to run them.
