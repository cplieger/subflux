# Set up subflux with commands

This page takes a new subflux from its first start to its first subtitle. It is for you if you run the `dev` image, which has no web page yet, so its settings are typed as commands.

You need `bash` on the Docker host, `curl` 7.82 or later, and the container running as the [quick start](../README.md#quick-start) says. The commands use `/opt/appdata/subflux`, the settings folder of the example `compose.yaml`. Keep one shell open for all the steps, since each one uses what the ones before it have set.

After each step, look at the answer. When it begins with `{"code":`, nothing was saved. Its `message` and its `fields` say what to put right before you go on.

## 1. Prepare the shell

Paste this block. It gives your shell a few short commands: `api` asks subflux something, and `save` replaces one section of its settings with what you send.

```bash
cd /opt/appdata/subflux
url=https://localhost:29310/api
api() {
  curl -sS --cacert tls-public/bundle.pem -H 'Wire-Version: 1.0' \
    -H @<(printf 'Authorization: Bearer %s' "$key") "$@"
  echo
}
tag() { api "$url/$1" | sed -n 's/.*"tag":"\([^"]*\)".*/\1/p'; }
save() { api -X PUT -H "If-Match: \"$(tag "$1")\"" --json @- "$url/$1"; }
json() { printf '"%s"' "$(printf %s "$1" | sed 's/[\\"]/\\&/g')"; }
```

## 2. Create your account

The first account is the owner, who may change everything. Choose a password of 15 to 128 characters. You do not see it while you type.

```bash
read -rsp 'Your new password: ' password; echo
```

Put your own name into the next block, such as your mail address, and paste it.

```bash
code=$(docker exec subflux /subflux admin setup-token)
curl -sS --cacert tls-public/bundle.pem -H 'Sec-Fetch-Site: same-origin' \
  --json @- "$url/auth/setup/password" <<END
{"token": "$code", "username": "alice@example.com", "password": $(json "$password")}
END
unset password code
```

The answer begins with `{"signed_in":`.

## 3. Create an API key

The commands below sign in with an API key, which may change the settings and the connections but not the accounts.

```bash
key=$(docker exec subflux /subflux admin create-key --label setup \
  --right view --right settings --right connections)
```

subflux shows an API key only once, and the variable is gone when you close the shell. You can always make another one.

## 4. Choose your languages

This asks for standard English subtitles for everything. [Languages](configuration.md#languages) shows how to ask for several, or for other ones depending on the audio.

```bash
save settings/languages <<'END'
{"value": {
  "default": [{"tag": "en", "variants": ["standard"], "hi_counts": true}],
  "tagged": [],
  "rules": [],
  "close_varieties": false
}}
END
```

## 5. Add Sonarr or Radarr

Copy the API key from the General page of that app's Settings, and paste it here. You do not see it.

```bash
read -rsp 'API key of the app: ' secret; echo
```

For `url`, use the address at which you open the app from another device, not `localhost`. For Radarr, write `"id": "movies"` and `"type": "radarr"`. This tries the app and saves nothing yet:

```bash
app=$(cat <<END
{"id": "tv", "type": "sonarr", "url": "http://192.0.2.10:8989", "api_key": $(json "$secret"),
 "enabled": true, "path_mappings": []}
END
)
api --json @- "$url/sources/test" <<<"$app"
```

Once the answer says `"ok":true`, add it:

```bash
api -H "Idempotency-Key: \"add-a-source-$(date +%s%N)\"" --json @- "$url/sources" <<<"$app"
```

If you have both Sonarr and Radarr, do this step twice. If your media has another path in subflux than in the app, fill in `path_mappings` as [Sources](configuration.md#sources) shows.

## 6. Switch on subtitle sites

These two need no account. Gestdown has subtitles for TV, and YIFY Subtitles for movies.

```bash
for site in gestdown yifysubtitles; do
  save "sites/$site" <<'END'
{"value": {"enabled": true, "priority": 0, "username": "", "languages": [],
  "options": {"use_hash": false, "include_ai_translated": false, "include_machine_translated": false}}}
END
done
```

Most sites ask for an API key, and with a few of them you find much more. SubDL, for example, has both movies and TV:

```bash
read -rsp 'API key from subdl.com: ' secret; echo
```

```bash
save sites/subdl <<END
{"value": {"enabled": true, "priority": 0, "username": "", "languages": [],
  "options": {"use_hash": false, "include_ai_translated": false, "include_machine_translated": false}},
 "secrets": {"api_key": $(json "$secret")}}
END
unset secret app
```

[Subtitle sites](configuration.md#subtitle-sites) lists every site with its name here and what it asks for.

## 7. See that it works

```bash
api "$url/readiness"
```

You should see `{"languages":"ready","sources":"ready","folders":"ready","sites":"ready","address":"missing"}`. That says the setup is complete. The address is only needed for passkeys, for single sign-on and for a reverse proxy, as [Security](hardening.md#give-subflux-its-address) explains.

| Word | What it means |
| --- | --- |
| `missing` | nobody has set it up, every site is off, or the source has no folder |
| `off` | it is set up and switched off |
| `waiting` | subflux has not asked it yet, so ask again in a minute |
| `refused` | it cannot be reached, refuses the key, or lacks one. `api "$url/sources"` or `api "$url/sites"` says which. For `folders`: none of them takes a file, and `api "$url/sources/tv/root-folders"` says of each what is wrong, such as `read_only` |
| `ready` | it answers. With several sources or folders, the best one counts |

Then look for problems, such as a media folder that subflux cannot find or cannot write to:

```bash
api "$url/status"
```

An empty `"conditions":[]` means subflux knows of none. [Monitoring](monitoring.md#condition-codes) explains each code that can stand there.

subflux now reads your library and searches for what is missing. After a few minutes `api "$url/history"` shows the first subtitle it has saved, and the file lies next to its video, such as `Movie.en.srt`.

The same calls drive everything else subflux does. The [API reference](api-reference.md) lists them. subflux shows the same page at `https://<host address>:29310/api/reference`, with the calls for signing in, people and API keys as well.
