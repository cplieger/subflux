# Configuration

This page lists every setting and command of subflux, for readers who write `config.yaml` by hand or want to change more than the setup wizard asks.

The `dev` branch is being rebuilt, so its image reads `/config/config.yaml` at start but has no setup wizard or Settings dialog yet. The rest of this page describes subflux once the rebuild lands.

## Where settings live

Settings live in `/config/config.yaml`. The Settings dialog on the web page edits every one of them except `auth.disable_auth`. A save that is accepted becomes the running settings with no restart, except `server.log_format` and `auth.disable_auth: true`, which only a start applies; the `restart_pending` condition reports a requested value that differs from the one in force. A save that fails its checks is refused, and the running settings stay as they were.

With no `/config/config.yaml`, subflux uses the defaults, and the first settings save writes the file. If the database refuses the defaults, such as when an admin signs in only through single sign-on, the start reports that refusal as it does for a file that does not load. You can also write the file before the first start. The Default column below is the value used when a key is absent from the file.

The file is one YAML mapping whose top-level keys are the sections below. A key subflux does not know is refused, so a typo is reported instead of ignored. Three YAML features are refused too: anchors and aliases (`&name`, `*name` and `<<`), explicit tags such as `!!str`, and a key written twice in one mapping. Repeat a value instead of sharing it, or put it in an environment variable.

Do not edit `config.yaml` while a settings save runs: a save reads the file again before it writes, and an edit made after that read can be overwritten. For a file edited by hand while subflux runs, see [Recovering settings](#recovering-settings).

A file that does not load leaves subflux running, as long as the rest of the start succeeds. Media scanning waits until the settings are activated, by a save or by a restart after you fix the file. The `server` and `auth` sections stay in force when they loaded, so a typo in another section never turns password sign-in back on or drops your proxy list.

## Recovering settings

This build serves no Settings dialog, so fix the settings by editing `config.yaml` and restarting subflux, which reads the file at start.

subflux records the state of `config.yaml`, its bytes or its absence, when it reads the file at start, after a save succeeds, and when it reads it again after a save it could not undo. A save reads the file again before it writes, and refuses to write when:

- the file is not in the recorded state (`config.yaml changed since subflux recorded it`). Restart subflux to load the file, or put the recorded bytes or the recorded absence back and save again.
- the file cannot be read (`config.yaml could not be read to check it for changes`). subflux reads it only as a regular file of at most 1 MiB that its user can read. A save passes this check again once the file is back in the recorded state.
- subflux has no recorded state (`subflux has no recorded state of config.yaml to check it against`), because one of those reads failed. No save passes this check in the running process: repair the file, or remove it to try the defaults, then restart subflux.

When a saved file cannot be activated and subflux cannot put the previous file back, the file may not match the running settings, and the `config` condition reports it. A later save that succeeds, or a restart, clears it.

## First start

At the first start, create the admin account with `docker exec subflux /subflux create-user <name> --role admin`, as [Security](hardening.md#the-first-admin-account) explains. This build serves no setup page or wizard, so write the settings below into `config.yaml`.

Once the web interface returns, the first start runs a guided setup:

- From scratch, every step is prefilled with defaults.
- With a `config.yaml` you wrote, every step the file already answers is prefilled and collapsed. Saved secrets show as present without their values. A fully valid file goes straight to a review screen with a **Finish** button, and collapsed steps stay open for review before you finish.

The sources step has a **Test connection** button. It checks the address and API key from the subflux server and reports the answer at the field. It is optional, but it catches a wrong address or a rejected key on the first step instead of at the final save. The same button is on both sections of the settings dialog later. Where a key is already saved, the test uses the stored one, so there is nothing to type again.

The test runs from subflux and not from your browser on purpose. `url` is the address subflux reaches the service at, while `public_url` is the address your browser uses for links. Only subflux can say whether its own scans will reach the service.

Reloading the page during setup returns you to the step you were on. Finishing saves the config and starts the sites, the source connections, the background scans and the login methods in place, with no restart.

## Every setting

Durations accept `s`, `m` and `h`, plus `D` for days, `M` for 730-hour months and `Y` for years. Fractions work, such as `0.5D`, and `s`, `m` and `h` combine, such as `1h30m`.

### `sources`

| Key | Default | Description |
| --- | --- | --- |
| `sources[]` | _(none)_ | The media sources subflux reads your library from, at most 16. A save checks each added entry, and each entry whose type, address, API key, path mappings or excluded tags changed, against its instance, and is refused if one does not answer or if the instance cannot list folders for an entry with no mappings, or no tags for an entry naming excluded tags. Saving with no change checks every instance again in the background |
| `sources[].id` | required | A name for the entry, unique in the list: 1 to 32 lowercase letters, digits and `-`. Alerts and metrics name the source by it |
| `sources[].type` | required | The app the source is: `sonarr` or `radarr`, the supported apps |
| `sources[].url` | required | The address subflux reaches the instance at |
| `sources[].api_key` | required | The API key from the General page of that app's Settings |
| `sources[].public_url` | _(unset)_ | The address your browser opens the instance at, for links on the web page, with no user name or password |
| `sources[].enabled` | `true` | Set `false` to stop reading from the instance while keeping its entry, which is still checked as written |
| `sources[].path_mappings[]` | `[]` | Up to 32 `{from, to}` pairs, for media mounted at another path in subflux than in the source's app: a path the instance reports under `from` is read under `to`. subflux writes subtitles only under each mapping's `to`, or with no mappings under the instance's root folders, up to 64 of them and never one that is or holds the folder of subflux's database |
| `sources[].path_mappings[].from` | required | An absolute path as the instance reports it |
| `sources[].path_mappings[].to` | required | The absolute path subflux reads it at |
| `sources[].exclude_tags[]` | `[no-subflux]` | Up to 32 tag labels, matched ignoring case. subflux skips the shows and movies that carry one. An empty list skips nothing. The default applies only when the instance lists tags; subflux does not read an instance that cannot list tags while this list names a label, and says so in the source's alert |

Sonarr and Radarr report no identity that tells one installation from another, so subflux cannot tell whether a new address or API key reaches the same library. Changing either reads the source again with one full scan. Its shows and movies stay listed, but subflux saves no subtitle for one until that scan has seen it. Changing the path mappings or excluded tags also starts a full scan, and the subtitles subflux saved go along to the new paths. Change the address first and the paths after that scan, not both at once: subflux recognizes a file by its path or by the number the application gave it, and with both changed it takes its own subtitles for files it did not write. Changing `public_url` only rescans the source so its links follow. Replacing an instance behind the same address and API key, for example by restoring another backup, is not detected; the source's next full scan, every `scan.whole_interval`, reads the replacement.

Each mapping's `to`, or each root folder when there are no mappings, is one media root: subflux checks that it is mounted before it writes there, and pauses that root alone when it is not. With no mappings, subflux reads the root folders again at the first `scan.change_interval` check at least 5 minutes after its last read, so a root folder added in the app is used from then on. When one root folder holds several separately mounted shares, give each share its own mapping with the same path on both sides, such as `{from: /media/tv, to: /media/tv}` and `{from: /media/anime, to: /media/anime}`. Each share is then its own media root, so an unmounted share pauses its own folder instead of reading as an empty folder under a root that still looks mounted.

### `languages`

| Key | Default | Description |
| --- | --- | --- |
| `languages` | required | The subtitle languages to fetch. List at least one target in `default` or a rule |
| `languages.close_varieties` | `false` | Download a close variety automatically when the exact one is missing, such as `pt-PT` or bare `pt` for a `pt-BR` target |
| `languages.default[]` | `[]` | The targets for items no rule matches, at most 16 |
| `languages.default[].tag` | required | The target's language tag, such as `en`, `pt-BR` or `zh-Hant` |
| `languages.default[].variants` | `[standard]` | Which versions to fetch: any of `standard`, `hi` (hearing-impaired) and `forced` |
| `languages.default[].hi_counts` | `true` | Whether a full hearing-impaired subtitle the video already has, in exactly this language, counts as the standard one. `false` looks for a standard one as well. A target that lists both `standard` and `hi` always asks for both |
| `languages.rules[].audio` | required | A language tag, such as `ja` or `pt-BR`. subflux tries an item's original language first, then each audio track, and the rule whose tag is closest wins |
| `languages.rules[].targets[]` | required | The targets for an item the rule matches, at most 16, each with a `tag`, `variants` and `hi_counts` as in `default`. An empty list fetches nothing and skips `default` |

Language tags are checked when the file loads, so a typo is reported at the start instead of matching nothing. Write each tag in its standard form, such as `en`, `pt-BR`, `es-419` or `zh-Hant`. The error names the form to use: `eng` answers "use en" and `pb` answers "use pt-BR". A Chinese target names its script, `zh-Hans` or `zh-Hant`. A file may hold at most 64 rules and 32 distinct target languages.

Subtitle files named the way other tools name them still count. For Brazilian Portuguese, set the target to `pt-BR`. Subflux writes `movie.pt-BR.srt` for Plex and also recognizes existing `movie.pb.srt` and `movie.pob.srt` files. European Portuguese uses `movie.pt-PT.srt`. Similarly, `movie.cht.srt` reads as `zh-Hant`. That is also why `cht`, `spl` and `es-LA` are refused as targets: a file named with them reads as Traditional Chinese or Latin American Spanish, so name those targets `zh-Hant` and `es-419`.

### `providers`

| Key | Default | Description |
| --- | --- | --- |
| `providers.<name>` | _(none)_ | The subtitle sites to search, by name: `opensubtitles`, `gestdown`, `subsource`, `subdl`, `betaseries`, `animetosho`, `yifysubtitles`, `hdbits`, `tsukihime`, `jimaku`, `subsro`, `assrt`, `subx`, `tvsubtitles` or `moviesubtitles`. Until a site is listed, subflux searches none |
| `providers.<name>.enabled` | `true` | Set `false` to stop searching a listed site while keeping its settings. A site that is off may leave its required keys empty |
| `providers.<name>.priority` | `0` | From 0 to 100. Among equally good results, the site with the lower number goes first, then the site whose name sorts first |
| `providers.<name>.settings` | per site | The site's account keys, listed below. Gestdown, AnimeTosho, TsukiHime, YIFY Subtitles, TVsubtitles.net and MovieSubtitles.org take none |
| `providers.opensubtitles.settings.username` | required | Your opensubtitles.com account name |
| `providers.opensubtitles.settings.password` | required | Your opensubtitles.com password |
| `providers.opensubtitles.settings.api_key` | required | An API key from opensubtitles.com/consumers |
| `providers.opensubtitles.settings.use_hash` | `true` | Match by the video's file hash, which is fast and exact when OpenSubtitles knows the file |
| `providers.opensubtitles.settings.include_ai_translated` | `false` | Also offer subtitles from OpenSubtitles' own AI translation |
| `providers.opensubtitles.settings.include_machine_translated` | `false` | Also offer older machine-translated uploads |
| `providers.subsource.settings.api_key` | required | An API key from subsource.net |
| `providers.subdl.settings.api_key` | required | An API key from subdl.com |
| `providers.betaseries.settings.token` | required | An API key from betaseries.com/en/account/api |
| `providers.hdbits.settings.username` | required | Your hdbits.org account name |
| `providers.hdbits.settings.passkey` | required | The passkey from your hdbits.org user settings |
| `providers.jimaku.settings.api_key` | required | An API key from your jimaku.cc account page |
| `providers.subsro.settings.api_key` | required | An API key from your subs.ro account |
| `providers.assrt.settings.token` | required | The API token from your assrt.net user panel |
| `providers.subx.settings.api_key` | required | An API key from your SubX profile's API keys |

### `scan`

| Key | Default | Description |
| --- | --- | --- |
| `scan.change_interval` | `30s` | How often subflux checks each source for imports, renames and deletes, from `10s` to `1h` |
| `scan.whole_interval` | `24h` | Time between the end of one full library scan and the start of the next, from `1h` to `720h` |

### `search`

| Key | Default | Description |
| --- | --- | --- |
| `search.min_fit` | `other` | The lowest fit class downloaded automatically: `other`, `same_source`, `same_release` or `exact`. [How subflux works](how-it-works.md) explains each |
| `search.min_fit_by_target` | _(none)_ | A minimum fit per target language, replacing `min_fit` for it, such as `{ja: same_release}`. Each key is a target listed in `languages`, spelled as it is there |
| `search.upgrade_window_days` | `7` | For how many days after a download a better fitting subtitle replaces it, from 0 to 365. `0` turns these upgrades off |
| `search.scan_delay` | `5s` | The least time between two automatic searches or downloads on one site, from `5s` to `10m`. YIFY Subtitles, SubX, TVsubtitles.net and MovieSubtitles.org wait at least `10s` whatever this says |

### `timing`

| Key | Default | Description |
| --- | --- | --- |
| `timing.sync` | `true` | Re-time each downloaded subtitle against a subtitle track inside the video |
| `timing.audio_fallback` | `false` | Also try the video's speech when its subtitle tracks cannot verify a download's timing. It is slower, and it can spot a different cut only when the video also has a usable subtitle track |

### `post_processing`

| Key | Default | Description |
| --- | --- | --- |
| `post_processing.strip_hi` | `false` | Remove hearing-impaired annotations such as `[music]` and speaker labels such as `JOHN:`. Overlapping annotations end at the first closing bracket, so `(a[b)c]` keeps `c]`, and a speaker label never takes the next line |
| `post_processing.strip_tags` | `true` | Remove `<i>`, `<b>`, `<u>`, `<s>` and `<font>` tags. Any other tag, such as `<iframe>`, stays as text |
| `post_processing.normalize_utf8` | `true` | Convert the text to UTF-8 from the encoding subflux detects, with the subtitle's language as a hint, and drop a byte order mark. In SRT files, decode escaped non-ASCII Latin letters such as `N&atilde;o` → `Não`. Text in an unknown encoding is written as it arrived |
| `post_processing.normalize_line_endings` | `true` | Convert line endings to CRLF, the SRT standard |
| `post_processing.clean_whitespace` | `true` | Trim lines and remove empty lines |
| `post_processing.remove_empty` | `true` | Drop subtitle lines left with no text |

### `embedded_subtitles`

| Key | Default | Description |
| --- | --- | --- |
| `embedded_subtitles.ignore_codecs` | `[pgs, vobsub]` | The formats of subtitle tracks inside a video that do not count as a subtitle it has, so subflux still downloads one: any of `srt`, `ass`, `ssa`, `webvtt`, `mov_text`, `pgs`, `vobsub`, `dvbsub`, `teletext`, `cea608` and `ttml` |

### `server`

| Key | Default | Description |
| --- | --- | --- |
| `server.trusted_proxies` | `[]` | The address of each reverse proxy, or its network, such as `172.18.0.0/16`, whose `X-Forwarded-For` and `X-Forwarded-Proto` subflux believes. Every machine in that network can claim to be any visitor. An entry that is neither, or that covers every address, is refused by a save that changes the list; one stored in the file is left out and raises the `trusted_proxies_refused` condition. See [Security](hardening.md#running-behind-a-reverse-proxy) |
| `server.allowed_hosts` | `[]` | Other host names subflux answers for, each with an optional port, such as `nas.lan` or `subflux.example.com:8374`. Ports 8373 and 8374 always answer an IP address, `localhost`, the hosts of `auth.passkey_origins` and, while OIDC is on, the host of `auth.oidc_redirect_url`, so list only another name, such as the reverse proxy's public name when no origin names it. Each host listed is also named in the certificate port 8374 serves, and a save that changes the list issues a new one with no restart. Because of that, a name must be dot-separated labels of ASCII letters, digits and hyphens, none starting or ending with a hyphen, its last label not a number such as `123` or `0x1f`: a name such as `subflux_app`, `nas-.lan` or `nas.123` is refused and stops the settings from loading. Port 8375, which serves `/healthz`, `/readyz` and `/metrics`, answers an IP address, `localhost` and the names listed here |
| `server.log_level` | `info` | `debug`, `info`, `warn` or `error` |
| `server.log_format` | `json` | `json` or `text`. A change takes effect at the next restart |

### `auth`

| Key | Default | Description |
| --- | --- | --- |
| `auth.password_login` | `true` | Password sign-in. While it is off, only a temporary password from `subflux temporary-password` signs in by password. A save that would leave a user with no way to sign in, such as turning this off while an admin has only a password, is refused. So is turning it off while the owner has no live temporary password, because the owner would be left without a password to sign in with if their other sign-in methods stop working |
| `auth.session_idle_timeout` | `24h` | Sign a session out after this long without use, from `5m` to 30 days. Lowering it shortens every signed-in session to it and signs out at once those already past it; raising it applies only to sign-ins after the save |
| `auth.session_absolute_timeout` | `168h` | Sign a session out after this long in any case, from the idle timeout to 90 days. Lowering it shortens every signed-in session to it and signs out at once those already past it; raising it applies only to sign-ins after the save |
| `auth.check_breached_passwords` | `false` | Refuse a new password found in known data breaches. When the check cannot be reached, the password is accepted |
| `auth.disable_auth` | `false` | Turn login off and treat every HTTPS request as an admin; a plain HTTP request is still refused. Read only at start: edit `config.yaml` and restart, since a settings save cannot change it |
| `auth.passkey_origins` | `[]` | The addresses passkeys sign in from, such as `https://subflux.example.com`: each an `https` origin with a host name, `https://localhost` included, and no path. Passkeys never run over plain `http`, so an `http` entry is refused. Empty turns passkeys off. See [Security](hardening.md#passkeys) |
| `auth.oidc_enabled` | `false` | Single sign-on through an OIDC provider. Once a provider is set up, an account linked to it signs in only by single sign-on, except the owner, which keeps its password and passkeys |
| `auth.oidc_issuer` | _(unset)_ | The provider's issuer URL, over `https` or `http` to a loopback address. Required while `oidc_enabled` is on, at most 255 bytes. subflux follows no redirect from the provider, so give its final address |
| `auth.oidc_client_id` | _(unset)_ | The client ID the provider gave subflux. Required while `oidc_enabled` is on, at most 255 bytes |
| `auth.oidc_client_secret` | _(unset)_ | The client secret. Required while `oidc_enabled` is on |
| `auth.oidc_redirect_url` | _(unset)_ | subflux's own address followed by `/api/auth/oidc/callback`, such as `https://subflux.example.com/api/auth/oidc/callback`, over `https` only: single sign-on never completes over plain `http`, a loopback address included. Its host holds letters, digits, hyphens and dots, no underscore, as each host subflux answers to. Required while `oidc_enabled` is on, at most 255 bytes |
| `auth.oidc_provider_name` | _(unset)_ | The provider's name as the sign-in screens show it, such as `Authelia`. Required while `oidc_enabled` is on, at most 64 characters. It follows RFC 8266's rules for names people read: no control, invisible, bidi or private-use character, and no emoji built with a joiner or a variation selector |
| `auth.oidc_auto_provision` | `false` | Create an account at a person's first OIDC sign-in, for people in `oidc_allowed_groups` only. Without it, an OIDC identity signs in only once it is linked to an existing account |
| `auth.oidc_allowed_groups` | `[]` | The `groups` claim values that may sign in by OIDC. While the list holds an entry, every OIDC sign-in, link, confirmation, invitation and recovery needs a `groups` claim that holds one of them, the owner's too. With an empty list, every linked account may. The values must match exactly what the provider sends, and a save does not check that anybody matches. While the list holds an entry, subflux also asks the provider for the `groups` scope, so the provider must know it. Required while `oidc_auto_provision` is on |

### `backup`

subflux makes a backup of the library database every night. [Backups](database-maintenance.md#backups) says what is in one and how to bring one back.

| Key | Default | Description |
| --- | --- | --- |
| `backup.enabled` | `true` | Make a backup every night |
| `backup.hour` | `2` | The hour of the backup, from 0 to 23, in the container's time zone. A backup that was missed is made after the next start, and a failed one is tried again after an hour |
| `backup.keep` | `7` | How many nightly backups to keep, from 1 to 365. When nothing changed since the night before, the new backup takes the place of that one, so the ones you keep reach further back |
| `backup.path` | _(unset)_ | The folder the backups go in. Unset, it is `/config/backups`. Another folder has to exist already, and can be a network share. It has to be outside the database's own folder, `/config/sqlite-live` |

### `metadata`

| Key | Default | Description |
| --- | --- | --- |
| `metadata.tmdb_token` | _(unset)_ | The API read access token from the API page of your TMDB account's settings. subflux ships with no token. With one, subflux reads from TMDB the episode order of a show whose source numbers it by a TMDB episode group, such as a DVD order, so its episodes can be matched to subtitles. Without one, such a show's episodes are listed as unidentified, with their downloaded subtitles kept, until a token is set. A show in TMDB's own season order needs no token. When TMDB refuses the token, the show's source alert says so and the show keeps its last state until the token is fixed. A save that adds, changes or removes the token is read at each source's next change check, with no full scan. Sonarr does not yet report a show's TMDB episode group, so no Sonarr show uses the token yet |

## Outbound proxy

subflux sends every request it makes, to Sonarr, Radarr, Plex, Jellyfin, the subtitle sites, SkyHook, TMDB and the sign-in checks, through the proxy these container variables name. It reads them once at start, so a change takes effect at the next restart. With none set, every request goes direct.

| Variable | Description |
| --- | --- |
| `HTTPS_PROXY` | The proxy for `https` requests, such as `http://proxy.lan:3128`. subflux opens a tunnel through it with `CONNECT`, so the proxy never sees the content, and still checks the site's certificate |
| `HTTP_PROXY` | The proxy for plain `http` requests, such as a Sonarr reached at an `http://` address. The proxy sees such a request in clear, with the server's API key or token, so name your LAN servers in `NO_PROXY` |
| `NO_PROXY` | The hosts that go direct: a comma-separated list of host names, where `example.com` also covers its subdomains and `.example.com` only them, IP addresses and CIDR ranges such as `192.0.2.0/24`, each with an optional `:port`, or `*` for every host. `localhost` and loopback addresses always go direct |

Each variable is also read in lowercase, `https_proxy`, `http_proxy` and `no_proxy`. For each pair, subflux uses the first value that is not empty, checking the lowercase form first.

A proxy is an `http://`, `https://` or `socks5://` URL with a host, an optional port, no path other than `/`, no query and no fragment other than an empty `#`. The host is an IP address without a zone, an IPv4 one in dotted decimal, or a DNS name of letters, digits, hyphens and underscores whose last label is not a number, an internationalized one in its `xn--` form. Each label of a name is 1 to 63 bytes and does not start or end with a hyphen, and the name is at most 253 bytes. Through a `socks5://` proxy, subflux names the subtitle sites, SkyHook and TMDB to the proxy by their built-in host names. `socks5h://`, which has the proxy look up every name, is refused. A SOCKS login's user name is 1 to 255 bytes and its password at most 255 bytes, and an `http://` or `https://` proxy's user name holds no colon. A value subflux uses that breaks one of these rules stops subflux at start with an error naming the variable and never the value, such as `could not use the outbound proxy settings: environment variable HTTPS_PROXY: not a valid proxy setting`.

For a proxy that asks for a login, put it in the URL, such as `http://user:password@proxy.lan:3128`. The URL is then a secret, so subflux never writes it to the log, an alert or an error. At start it logs only which of the variables are set.

## Environment variables in config.yaml

String values in `config.yaml` can read environment variables with the braced `${VAR}` form, so secrets stay in the container environment while the file holds the structure:

```yaml
providers:
  opensubtitles:
    settings:
      username: alice
      password: ${SUBFLUX_OPENSUBTITLES_PASSWORD}
      api_key: ${SUBFLUX_OPENSUBTITLES_KEY}
```

Only `SUBFLUX_*` names are read, so a file cannot read the container's other variables. A reference to any other name, and a `SUBFLUX_*` variable that is not set, is an error naming it, and the section holding it does not load. A variable that is set but empty becomes an empty string. Variables are read after the YAML is parsed, and only in values, so an environment value cannot change the file's structure. A value read from a variable may itself hold `${`, but a value written in the file cannot hold a literal `${`, since there is no escape for it.

## Command line

With no arguments, `subflux` runs the server. `subflux health` is the probe the image's `HEALTHCHECK` runs: it GETs `/healthz` from the server on `127.0.0.1` at `OPS_LISTEN_ADDR`'s port, 8375 by default, and exits 0 on a `2xx` answer and 1 otherwise, writing the reason to stderr. `subflux --help` prints the usage line.

The other commands ask the running server to act, through a socket that answers only processes inside the container running as subflux's own user. Run each with `docker exec subflux /subflux <command>`, without `--user`: a command run as another user, root included, is refused. Each acts as the admin socket, which the security log names as the actor. A refused command prints a one-line JSON error and exits 1, except `enable-password-login`'s refused settings, which it prints one field per line under a heading, and a command line that is not one of these exits 2 after printing its usage.

| Command | What it does |
| --- | --- |
| `temporary-password <user>` | Prints a temporary password alone on stdout, and on stderr when it expires and how the user spends it. It is valid for 24 hours and for one sign-in, after which the user sets a password or passkey of their own, or the owner a password, and then signs in with it; it signs the user out everywhere: their password, authenticator app and recovery code are cleared, their sessions and API keys are revoked and their sign-in locks cleared. For an account the SSO mode keeps on single sign-on, the user instead starts account recovery by single sign-on and links the account with its name and this password, and their own password, authenticator app, recovery code and sign-in locks are kept. stderr says to use the password over HTTPS. A linked account that signs in only by single sign-on is refused with `sso_linked`, and while single sign-on is on before its mode is first stored, every linked account but the owner's is: use `relink-oidc` for one. A disabled account is refused with `forbidden` (`account_disabled`) before any other check. When no sign-in could spend the password, it is refused with `no_recovery_method` before anything is cleared: with password sign-in off and no `auth.passkey_origins`, run `enable-password-login` or list an HTTPS origin first; for the owner, while password sign-in is off whatever `auth.passkey_origins` lists, run `enable-password-login` first; for an account kept on single sign-on, turn `auth.oidc_enabled` on and make sure the identity provider answers when the command runs; with config.yaml's auth section failing to load, repair it first for a linked account. This build serves no sign-in page, so stderr also says the password is spent at a build that serves one |
| `reset-second-factor <user>` | Deletes the user's authenticator app and recovery code and signs them out everywhere, for a lost phone; their password, passkeys and API keys stay. A user holding neither is refused with `no_second_factor` |
| `relink-oidc <user>` | Removes the user's single sign-on link and prints a temporary password, in one step, for a person whose identity provider account changed. The password works as `temporary-password`'s does on the account without its link: when the SSO mode keeps every account on single sign-on, the person starts account recovery by single sign-on with their new identity and links it with the account's name and this password; otherwise they sign in with it and set a password, as stderr says. A user with no link is refused with `not_linked`, and the command is refused as `temporary-password` is, judged on the account without its link |
| `create-user <user> [--role admin\|user]` | Creates a user, `user` by default, and prints a temporary password for it as `temporary-password` does: valid for 24 hours and one sign-in, after which the user sets a password or passkey of their own, or the owner a password. When no sign-in could spend that password, such as with password sign-in off and no `auth.passkey_origins`, it is refused with `no_recovery_method` before the user is created. While no owner exists, such as on a new or reset database, it creates only one admin, which becomes the owner, and refuses with `forbidden` a regular user (`first_account_admin`), an admin while `auth.password_login` is off (`first_owner_needs_password_login`: run `enable-password-login` first) or while config.yaml's auth section fails to load (`first_owner_needs_auth_settings`: repair it first), and a second admin while the first is being made the owner (`first_owner_pending`). If `create-user` fails after storing the user, run `temporary-password <user>` for it; for the first admin, restart subflux first, which makes it the owner |
| `create-key <user> --label <text> [--scope <scope>]...` | Creates an API key for the user and prints it once. The label is required and must differ from the label of every unexpired key the user holds. Each `--scope` is one of `read`, `operate` and `admin`; with none, the key has the user's full access. No key manages users or creates keys, full access included |
| `setup-token` | Prints a one-time setup token, valid for 24 hours, while no account exists; a new one voids the last. This build serves no setup page that accepts it: create the first account with `create-user` |
| `enable-password-login` | Saves the settings subflux runs with, not the file on disk, with `auth.password_login: true`, for when no other sign-in method works. When subflux still runs on the defaults it loaded at start, password sign-in is already on and it writes nothing. Otherwise it reports the errors when those settings hold no document to save, such as a file that is not one mapping, or when the save fails, including by the check of `config.yaml` that [Recovering settings](#recovering-settings) describes |
| `store [--verify]` | Prints the library database's counts and sizes, as [Database maintenance](database-maintenance.md#looking-at-the-database) describes |
| `fingerprint` | Prints the SHA-256 fingerprint of the local TLS root on a line starting `root:`, and of the certificate port 8374 serves a new connection now on a line starting `serving:`, each as colon-separated hex pairs, the form browsers and `openssl x509 -fingerprint -sha256` show. The root's stays the same across restarts and saves of `server.allowed_hosts`; the serving certificate's changes each time it is re-issued. Before you type anything past a browser's certificate warning on port 8374, compare the fingerprint the browser shows with the serving line |
| `stage-root` | Stages a new local TLS root beside the live one and adds it to `/config/tls-public/bundle.pem`; the live root keeps signing. Prints the `root:` and `serving:` lines, then the new root's fingerprint on a line starting `candidate:`. Run again while a candidate is staged, it prints the same one. The first step of [Rotating the root](hardening.md#rotating-the-root) |
| `activate-root <fingerprint>` | Makes the staged candidate whose fingerprint is given, as `stage-root` printed it, the live root, and prints the new `root:` and `serving:` lines. Any other fingerprint is refused with `root_refused`, and so is every fingerprint but the live root's when no candidate is staged. Run again with the same fingerprint after a run that failed partway, it finishes. The fourth step of [Rotating the root](hardening.md#rotating-the-root) |

A user name is matched ignoring case, so `Alice` and `alice` are one user.
