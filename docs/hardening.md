# Security

This page covers accounts, passkeys, single sign-on, API keys, a locked-down container and what the subflux image contains. It is for readers who share subflux with others, or who audit what they run. [HTTPS and reverse proxies](https.md) is a page of its own.

## How people sign in

Everybody signs in, always. No setting turns that off. People use a password, a passkey or single sign-on, and a password can ask for a code from an authenticator app too. Scripts use an [API key](#api-keys-and-their-rights).

- A password has 15 to 128 characters.
- A browser is signed out after 30 minutes without use, and after 7 days on a device its user has called trusted. With [single sign-on](#single-sign-on) the provider is also asked once an hour whether somebody is still let in.
- One client address can fail 10 times in 15 minutes, and an IPv6 client counts as its whole `/64` network. One account can fail 20 times an hour from browsers that have not signed in to it before. After that, further tries are refused until the oldest one is that long ago.
- subflux checks at most four passwords at once, at 19 MiB of memory each. A sign-in beyond that is answered with `503 auth_busy`, counts as no failure, and can be tried again at once.

An owner may do everything. Every other person has only the [rights](#api-keys-and-their-rights) an owner gives them. Only an owner changes how people sign in and how subflux is reached.

## The first account

The first account is the owner. subflux asks for a code before it makes that account, so nobody who finds a new subflux first can take it. `docker exec subflux /subflux admin setup-token` prints the code. It works for one day.

A browser on your own network needs no code. subflux still asks for one when the request comes through a proxy or through the Docker host itself, when there is a backup in `/data/backups`, and after you have reset the accounts.

## Give subflux its address

subflux answers at every IP address of its host. A host name has to be listed first, and passkeys and single sign-on work only at the one `address`. These settings are an owner's, and no API key can change them. Until the web page returns, you sign in from the shell.

Paste this first, in `bash` on the Docker host:

```bash
cd /opt/appdata/subflux
url=https://localhost:8374/api
signin=$(mktemp -d)
person() {
  curl -sS --cacert tls-public/bundle.pem -b "$signin/cookies" -c "$signin/cookies" \
    -D "$signin/answer" -H 'Wire-Version: 1.0' -H 'Sec-Fetch-Site: same-origin' \
    -H "Account-Expect: \"$(cat "$signin/hint" 2>/dev/null)\"" "$@"
  echo
  sed -n 's/^account-hint: *"\([^"]*\)".*/\1/ip' "$signin/answer" | grep . >"$signin/new" &&
    mv "$signin/new" "$signin/hint"
}
change() {
  local tag=$(person "$url/$1" | sed -n 's/.*"tag":"\([^"]*\)".*/\1/p')
  person -X PUT -H "If-Match: \"$tag\"" --json @- "$url/$1"
}
json() { printf '"%s"' "$(printf %s "$1" | sed 's/[\\"]/\\&/g')"; }
```

Type the password of an owner. You do not see it.

```bash
read -rsp 'Password: ' password; echo
```

Sign in with that owner's name:

```bash
person --json @- "$url/auth/login/password" <<END
{"username": "alice@example.com", "password": $(json "$password")}
END
unset password
```

The answer begins with `{"signed_in":`. If it begins with `{"pending":`, the account asks for a second step, as [When somebody cannot sign in](#when-somebody-cannot-sign-in) shows. Then save what fits your network. This replaces the whole section:

```bash
change signin/reach <<'END'
{"value": {
  "address": "https://subflux.example.com",
  "names": ["nas.lan"],
  "trusted_proxies": []
}}
END
```

You have 10 minutes for the changes, and then you sign in again. `rm -r "$signin"` ends it on this side when you are done.

- `address` is the one address people use, an `https` address with a host name and no path. It can have a port, such as `https://nas.lan:8374`.
- `names` are further host names, each with an optional port. List `subflux` when another container calls it by that name, Prometheus for example.
- `trusted_proxies` is for a [reverse proxy](https.md#running-behind-a-reverse-proxy) that reaches port 8373.

Each name also goes into the certificate that port 8374 serves, so it needs letters, digits, hyphens and dots alone. A new certificate is made at once, with no restart.

A save that would drop the name you are using at that moment is refused with `name_in_use`. One that would stop trusting the proxy you came through is refused with `proxy_in_use`. An owner always has a password, and it works at the IP address too, so no save here can lock an owner out. If a wrong value keeps everybody out all the same, `docker exec subflux /subflux admin reset-reach` empties `names` and `trusted_proxies`, and the IP address always works. `admin allowed-hosts` and `admin trusted-proxies` change one of the two lists alone.

## When somebody cannot sign in

`docker exec subflux /subflux admin temporary-password <name>` prints a password for them, an owner included. It works once, within a day. It only opens the step in which they choose a new password, and with that one they then sign in. If they have lost their authenticator app too, add `--reset-second-factor`. For [the app alone](#when-the-phone-is-lost) there is a lighter way.

Until the web page returns, that step is typed too. Prepare the shell as [Give subflux its address](#give-subflux-its-address) shows, and sign in there with the temporary password. The answer begins with `{"pending":` and holds a `ticket` and what comes `next`:

- With `second_factor`, send a code from the authenticator app, and read the next answer: `person --json '{"ticket": "…", "code": "123456"}' "$url/auth/login/code"`. Each sign-in of somebody who has [such an app](#add-an-authenticator-app) asks for it.
- With `set_credential`, choose the new password and sign in again with it:

```bash
read -rsp 'New password: ' password; echo
```

```bash
person --json @- "$url/auth/login/set-password" <<END
{"ticket": "the-ticket-from-the-answer", "password": $(json "$password")}
END
```

## Add an authenticator app

With an authenticator app on their account, somebody who signs in with a password also needs the code that the app shows. Passkeys, single sign-on and API keys go on without one. Everybody adds the app to their own account.

Until the web page returns, prepare the shell and sign in as [Give subflux its address](#give-subflux-its-address) shows, with your own name and password. Then ask for a new secret:

```bash
person -X POST "$url/auth/totp/begin"
```

1. In the authenticator app, add an account by hand, and type the `text` of the answer as its key. Leave the rest as it is: the code goes by the time and has 6 digits.
2. Within 10 minutes, send the `ticket` of the answer and the code that the app shows:

   ```bash
   person --json '{"ticket": "…", "code": "123456"}' "$url/auth/totp/finish"
   ```

3. Keep the `recovery_code` of this answer, and not on the phone. subflux shows it only once. It takes the place of the app [when the phone is lost](#when-the-phone-is-lost).

To remove the app again, send a code from it: `person --json '{"code": "123456"}' "$url/auth/totp/remove"`.

### When the phone is lost

Sign in with the password. The answer begins with `{"pending":` and holds a `ticket`. The recovery code then opens the step that adds the app on another phone:

1. Send the recovery code. The answer has a new `ticket`, which the next two steps use:

   ```bash
   person --json '{"ticket": "…", "code": "XXXX-XXXX-XXXX-XXXX"}' "$url/auth/login/recovery-code"
   ```

2. Ask for a new secret, and type its `text` into the authenticator app:

   ```bash
   person --json '{"ticket": "…"}' "$url/auth/pending/totp/begin"
   ```

3. Send the code that the app shows. You are signed in then, the lost app and the used recovery code count no more, and the answer has a new `recovery_code`:

   ```bash
   person --json '{"ticket": "…", "code": "123456"}' "$url/auth/pending/totp/finish"
   ```

Without the recovery code, `docker exec subflux /subflux admin reset-second-factor <name>` takes the app off an account, an owner's too. The password, the passkeys and the API keys stay.

## Passkeys

Passkeys work once `address` is set, and only there. A passkey belongs to a host name, so subflux offers none at an IP address.

**When you change the host of `address`, every passkey stops working,** because each one stays bound to the old name. subflux warns with `people_stranded` when somebody would then have no way to sign in. Give those people a password first.

## Single sign-on

People can sign in with an OpenID Connect provider, such as Authelia or Authentik. Set `address` first. At the provider, register `<address>/api/auth/oidc/callback` as the redirect address. Then save the section, signed in as [Give subflux its address](#give-subflux-its-address) shows:

```bash
read -rsp 'Client secret from the provider: ' secret; echo
```

```bash
change signin/single_sign_on <<END
{"value": {
  "enabled": true,
  "issuer": "https://login.example.com",
  "client_id": "subflux",
  "provider_name": "Authelia",
  "allowed_groups": ["subflux"],
  "auto_provision": false,
  "ask_hourly": true
}, "secrets": {"client_secret": $(json "$secret")}}
END
unset secret
```

- Somebody who is linked to the provider can sign in either way, by the provider or as before.
- With `allowed_groups`, only people whose `groups` claim holds one of the names can sign in. subflux then also asks the provider for the `groups` scope, so the provider has to know it. The names must match exactly.
- With `auto_provision`, a person in one of those groups gets an account at their first sign-in, which may only look. Without it, somebody signs in this way once their account is linked.
- With `ask_hourly`, subflux asks the provider about everybody who uses it, once an hour. Somebody you switch off there or take out of `allowed_groups` is signed out within that hour, or two with Authelia. If they come in by the provider alone, their API keys rest too. An owner is never signed out this way. Disable an account in subflux to end everything at once.
- A provider that cannot be asked, `ask_hourly` set to `false` or an empty `allowed_groups` means that people sign in through the provider again once a week. Until then somebody you switch off there stays signed in. With `ask_hourly` set to `false` their API keys go on working too, also those that rested, so disable their account in subflux.
- subflux asks the provider in the background. When it does not answer, everything else goes on, and single sign-on works within 30 seconds once the provider is back.

**Allow subflux to ask.** Some providers need a setting for it:

| Provider | What to set there |
| --- | --- |
| Authentik | At the provider of subflux, tick the scope `offline_access` and the grant "Refresh token" |
| Authelia | Allow the scope `offline_access` for the client, and give its refresh tokens a life of 30 days. It then shows its consent page at each sign-in |
| Keycloak, Pocket ID | Nothing |
| Zitadel | Tick the grant "Refresh Token" at the app, and "Assert Roles on Authentication" at the project |

The condition `login_service_not_asked` says that the provider does not let subflux ask. [What the provider needs](https://github.com/cplieger/access/blob/dev/docs/oidc.md#what-the-provider-needs-to-be-asked) lists ten more.

**To let linked people in by the provider alone,** say so once. An owner keeps their password and passkeys, as the way back in when the provider fails:

```bash
person --json '{"mode": "for_linked"}' "$url/auth/sso/apply"
```

With `alongside` in its place, both ways work again. Do that before you switch single sign-on off, since a save with `enabled` set to `false` is refused with `single_sign_on_in_use` until then. Whoever has neither a password nor a passkey needs a [temporary password](#when-somebody-cannot-sign-in) afterwards.

## API keys and their rights

An API key may do only what you name when you make it, on the server with `admin create-key` or as a signed-in person through the API.

| Right | What it allows |
| --- | --- |
| `view` | See your films and episodes, which subtitles are missing, what subflux did, and when backups are made and how many stay |
| `watch` | Play pieces of your films and episodes, for fitting a subtitle |
| `get_subtitles` | Search the sites, download, upload a file, correct the timing and lock a subtitle. It uses up the daily numbers of the sites |
| `delete_subtitles` | Remove subtitle files from the disk for good, also files subflux did not write |
| `settings` | The languages, the timetable, the timing and the other settings beside the connections, starting a full scan or a backup, and where, when and how many backups are made |
| `connections` | The addresses and keys of the media sources, the media servers and the subtitle sites |

Two more are for programs that manage people or API keys. Give them to an API key only for that, through the API, since `admin create-key` refuses them:

- `users` creates, changes and removes people and their invitations. An API key with it reaches no owner and nobody who has `users` themselves, gives nobody that right, and gives no right that it lacks.
- `api_keys` makes, renames and ends API keys of the person it belongs to. None of them can do more or lasts longer than the API key that made it.

**An API key never sends a stored key to another address.** Whoever changes the address of a source or a media server with an API key has to give its key in the same call. So has a person with `connections` who is no owner. An owner who has signed in within the last 10 minutes need not.

A person's API keys end when their password changes, when they get a temporary password, and when their account is disabled.

## What subflux checks

- Each subtitle site's address is checked before every request, so a site cannot make subflux call a service on your network.
- No password, key or token is ever sent back by the API. The database holds them encrypted with the key in `/data/keys`, and no backup has them.
- An archive that expands far beyond its size is refused.
- Every answer from an outside service has a size limit and is checked before use.

## Running subflux on the internet

subflux is built for your own network. If you put it on the internet anyway:

- **Let the internet reach the proxy and nothing else.** Forward no port of your router to 8373, 8374 or 8375. A gate at the proxy protects nothing when somebody can go around it.
- **Put it behind a reverse proxy that serves HTTPS only,** set up as [Running behind a reverse proxy](https.md#running-behind-a-reverse-proxy) says. subflux sends `Strict-Transport-Security: max-age=31536000` on every answer over HTTPS. Add `includeSubDomains` at the proxy if you want it.
- **Create the owner before you open it.**
- **Prefer single sign-on with `allowed_groups`,** or a gate at the proxy such as Authelia or Authentik, so a sign-in passes your provider's own protections first.
- **Use passkeys** for the accounts without single sign-on.
- **Know what answers without a sign-in.** On port 8374 those are a page that only says what this build is, the sign-in calls, and the description of the API. On port 8375 they are `/healthz`, `/readyz` and `/metrics`, so never send that port through the proxy.

subflux watches for exposure it can see. When a client with a public address reaches it over plain HTTP, or through a proxy that `trusted_proxies` does not list, it logs a warning at most once an hour. `api "$url/reach/exposure"` says why for 24 hours after the last such request. The function `api` is from [Prepare the shell](setup.md#1-prepare-the-shell).

## A locked-down container

subflux needs no Linux capability and writes only to `/data` and to your media folders. So these lines fit under the service in your `compose.yaml`:

```yaml
    read_only: true
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true
```

To keep port 8375 private, set `OPS_LISTEN_ADDR` to `127.0.0.1:8375`, or do not publish it.

## What the image contains

The image has no shell and no package manager. It runs as the user in your `compose.yaml`, or as `nonroot` (UID 65532) without one. Every pin below is tracked by automated pull requests. The two media libraries are built from source in the image, because no distribution ships them in the shape subflux needs.

| Component | Source |
| --- | --- |
| Base image | `gcr.io/distroless/static-debian13:nonroot`, pinned by digest |
| FFmpeg and ffprobe | built from source at a pinned release tag, statically linked, without network support |
| x264 | built from source at a pinned commit, because upstream publishes no release tags |
| Go modules | `go.mod` and `go.sum` |

Images are published for `amd64` and `arm64`, with cosign signatures and SBOM attestations, which [Checking a signature](https://github.com/cplieger/docs/blob/main/docs/images.md#checking-a-signature) and [Reading the software bill of materials](https://github.com/cplieger/docs/blob/main/docs/images.md#reading-the-software-bill-of-materials) show how to check. The license text of every bundled component is under `/usr/share/licenses/` in the image.
