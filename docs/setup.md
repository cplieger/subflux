# Set up subflux with commands

This page takes a new subflux from its first start to its first subtitles. It is for you if you run the `dev` image, which has no web page yet, so its settings are typed as commands.

You need `bash` on the Docker host, `curl` 7.82 or later, and the container running as the [quick start](../README.md#quick-start) says. The commands use `/opt/appdata/subflux`, the settings folder of the example `compose.yaml`. Keep one shell open for all the steps, since each step uses what the ones before it have set.

## 1. Prepare the shell

Paste this block. It gives your shell two short commands: `api` asks subflux something, and `save` replaces one section of its settings.

```bash
cd /opt/appdata/subflux
url=https://localhost:8374/api
api() {
  curl -sS --cacert tls-public/bundle.pem -H 'Wire-Version: 1.0' \
    -H @<(printf 'Authorization: Bearer %s' "$key") "$@"
  echo
}
save() {
  local tag=$(api "$url/$1" | sed -n 's/.*"tag":"\([^"]*\)".*/\1/p')
  api -X PUT -H "If-Match: \"$tag\"" --json @- "$url/$1"
}
```

## 2. Create your account

The first account is the owner, who may change everything. Choose a name, such as your mail address, and a password of 15 characters or more, without `"` and `\`.

```bash
read -rsp 'Password: ' password; echo
code=$(docker exec subflux /subflux admin setup-token)
curl -sS --cacert tls-public/bundle.pem -H 'Sec-Fetch-Site: same-origin' \
  --json @- "$url/auth/setup/password" <<END
{"token": "$code", "username": "alice@example.com", "password": "$password"}
END
```

The answer begins with `{"signed_in":`. If it begins with `{"code":`, the `message` after it says what to change.

## 3. Create an API key

The commands below sign in with a key, which may change the settings and the connections but not the accounts.

```bash
key=$(docker exec subflux /subflux admin create-key --label setup \
  --right view --right settings --right connections)
```

subflux shows a key only once. The variable is gone when you close the shell, so save the key in your password manager if you want to use it again.

## 4. Choose your languages

This asks for standard English subtitles for everything. [Languages](configuration.md#languages) shows how to ask for several, or for other ones depending on the audio.

```bash
save settings/languages <<'END'
{"value": {
  "default": [{"tag": "en", "variants": ["standard"], "hi_counts": true}],
  "rules": [],
  "close_varieties": false
}}
END
```

A save that worked answers with the section as it is now. One that did not changes nothing, and its `fields` name each value to put right.

## 5. Add Sonarr or Radarr

Take the API key from the General page of that app's Settings. For `url`, use the address at which you open the app from another device, not `localhost`. Try it first:

```bash
app='{"id": "tv", "type": "sonarr", "enabled": true, "path_mappings": [],
  "url": "http://192.0.2.10:8989", "api_key": "the-key-from-Sonarr"}'
api --json @- "$url/sources/test" <<<"$app"
```

Once the answer says `"ok":true`, add it:

```bash
api -H "Idempotency-Key: \"add-a-source-$(date +%s%N)\"" --json @- "$url/sources" <<<"$app"
```

Do the same for Radarr with `"type": "radarr"` and another `id`. If your media has another path in subflux than in Sonarr or Radarr, fill in `path_mappings` as [Sources](configuration.md#sources) shows.

subflux now reads your library, and saves subtitles as soon as a site is switched on.

## 6. Switch on a subtitle site

Gestdown needs no account:

```bash
save sites/gestdown <<'END'
{"value": {"enabled": true, "priority": 0, "username": "",
  "options": {"use_hash": false, "include_ai_translated": false, "include_machine_translated": false}}}
END
```

A site with an API key takes it under `secrets`, such as SubDL:

```bash
save sites/subdl <<'END'
{"value": {"enabled": true, "priority": 0, "username": "",
  "options": {"use_hash": false, "include_ai_translated": false, "include_machine_translated": false}},
 "secrets": {"api_key": "the-key-from-subdl"}}
END
```

[Subtitle sites](configuration.md#subtitle-sites) lists every site with its name here and what it asks for.

## 7. See that it works

```bash
api "$url/readiness"
```

You should see `{"languages":"ready","sources":"ready","sites":"ready","address":"missing"}`. The address is only needed for passkeys, for single sign-on and for a reverse proxy, as [Security](hardening.md#give-subflux-its-address) explains.

| Word | What it means |
| --- | --- |
| `missing` | nobody has set it up |
| `off` | it is set up and switched off |
| `waiting` | subflux has not asked it yet, so ask again in a minute |
| `refused` | it cannot be reached, refuses the key, or lacks one. `api "$url/sources"` or `api "$url/sites"` says which |
| `ready` | it works |

`api "$url/status"` shows what subflux does at the moment and every problem it knows of. `api "$url/history"` lists the subtitles it has saved.

The same calls drive everything else subflux does. The [API reference](api-reference.gen.md) lists them all, and subflux shows the same page at `https://<host address>:8374/api/reference`.
