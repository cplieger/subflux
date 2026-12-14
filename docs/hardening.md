# Security

This page covers logins, the first admin account, reverse proxies, passkeys, API keys and what the subflux image contains, for readers who expose subflux beyond one machine or audit what they run.

## Logins

Login is on by default. Users sign in with a password, a passkey or OIDC single sign-on, and an admin can create API keys for scripts.

Sign-in attempts are rate-limited. One client address may fail 10 times in 15 minutes, an IPv6 client counting as its whole `/64` network, and one account 100 times an hour from browsers that have not signed in to it before, before further attempts are refused until the oldest failure ages out. A password check uses 19 MiB of memory, and subflux runs at most four at once, so a burst of sign-ins cannot exhaust the host's memory: a sign-in beyond that answers `503 auth_busy`, counts as no failure and can be tried again at once.

`auth.disable_auth: true` turns login off and treats every HTTPS request as an admin; a plain HTTP request is still refused. subflux reads it only at start, so set it in `config.yaml` and restart. It then logs a warning and shows an alert on the web page until you remove the setting. When subflux refuses the sign-in settings at start, login stays on whatever `disable_auth` says, and a `restart_pending` condition says that the `disable_auth: true` in `config.yaml` turns login off at a restart that accepts them. If the auth section does not load at all, that condition shows once a save repairs it.

## The first admin account

Until the first account exists, subflux logs this line at every start:

```text
no account exists yet; create the owner with `subflux create-user <name> --role admin`, after `subflux enable-password-login` if auth.password_login is false
```

Run `docker exec subflux /subflux create-user <name> --role admin`. It prints a temporary password, valid for 24 hours and one sign-in, after which the owner sets a password of their own; it is spent at a build that serves a sign-in page. The command reaches subflux through a socket that answers only processes inside the container running as subflux's own user, so run it without `--user`, and this build serves no setup page, so no visitor over the network can create the account. The first admin becomes the owner, and needs password sign-in on, since a password is the owner's way back in when its other methods fail: with `auth.password_login: false`, run `docker exec subflux /subflux enable-password-login` first. While no owner exists, a regular account and a second admin are refused.

After an upgrade that resets the accounts, the same command creates the owner again, as [Database maintenance](database-maintenance.md#when-the-accounts-reset) explains.

## What subflux checks

- Each subtitle site's address is checked before every fetch, so a site cannot make subflux request a service on your network.
- Saved site passwords, API keys and tokens are left out of every settings answer to the browser. An empty secret field on save keeps the stored value.
- Archive extraction refuses archives that expand far beyond their size.
- Every answer from an outside service is size-capped and checked before use.

A saved secret stays with its entry when its address changes: an admin who points a source or site entry at another URL sends the stored API key or password there. Admin access therefore controls every credential subflux holds, so give the admin role only to people you would trust with them.

## Running behind a reverse proxy

Behind a [reverse proxy](https://github.com/cplieger/docs/blob/main/docs/reverse-proxy.md), subflux sees the proxy's address and not the browser's. Set `server.trusted_proxies` to the proxy's own IP address. subflux then reads the real client address from a trusted `X-Forwarded-For` header. It uses that address for the security log, the login rate limit, the session record and the access log, as in this example:

```yaml
server:
  trusted_proxies:
    - 198.51.100.7
```

`X-Forwarded-For` is read only when the direct peer is listed, from right to left, so a client cannot fake its address. Each entry is one address: a range such as `198.51.100.0/24` would let every host inside it, any container on a shared network included, choose the address subflux logs and rate-limits. A save that changes the list is refused when an entry is not one IP address, is a range, or is one of the host's default gateway addresses, since with Docker's port publishing every client can arrive from the gateway. An entry like that already in `config.yaml` leaves no proxy trusted and raises the `trusted_proxies_refused` condition, naming the entry's position. subflux still starts, and a save that leaves the list as it is still goes through. To fix it, replace the entry in `config.yaml` and restart subflux. subflux re-checks the entries when the host's network changes, so while any entry is a default gateway address, subflux trusts none of them. Leave `server.trusted_proxies` empty, the default, when nothing sits in front of subflux. The direct peer is then used and `X-Forwarded-For` is ignored.

subflux takes no password or API key over plain HTTP and signs no one in over it, and port 8374 serves plain HTTP, so every sign-in goes through the proxy's HTTPS. It reads no session cookie over plain HTTP either, so signing out over it is refused with 403 `auth_https_required` too. A request counts as HTTPS only when its direct peer is listed, such as `198.51.100.7` above, and sends exactly one `X-Forwarded-Proto: https`, which the proxy must set itself; Caddy does. Pin the proxy's address, for Docker a fixed `ipv4_address` on the network it shares with subflux, list exactly that address, and keep the hop from the proxy to subflux on the host or a private network.

List the proxy before you expose subflux. Through a proxy that is not listed, every request reads as plain HTTP, so no sign-in through it succeeds, and the security log and rate limit see the proxy's address instead of the client's.

## Blocking DNS rebinding

Port 8374 answers an IP address, `localhost`, the hosts of `auth.passkey_origins` and, while OIDC is on, the host of `auth.oidc_redirect_url`, and the exact host names `server.allowed_hosts` lists, each with an optional port. A request whose `Host` header is none of these is refused with 403 `host_not_allowed` before it reaches any page or API route. A request on an allowed host whose path is not in its canonical spelling, such as `//settings`, `/api/./jobs` or a segment that decodes to `..`, is refused with 400 `non_canonical_path`. Port 8375, which serves only `/healthz`, `/readyz` and `/metrics`, answers only the listed names and a request from inside the container to `localhost` or a loopback address, as the image's healthcheck sends, but no other name and no IP address or `localhost` from outside it; to keep it private, set `OPS_LISTEN_ADDR` to `127.0.0.1:8375` or do not publish the port:

```yaml
server:
  allowed_hosts:
    - nas.lan
    - subflux
```

This closes a gap the cross-origin check leaves open. In a DNS rebinding attack, a malicious page makes its own host name resolve to subflux's address. The browser's request then carries the attacker's name in both `Origin` and `Host`, they agree, and the cross-origin check lets it through. Only an exact `Host` check stops it. An IP address names no one's domain, so admitting every one opens no rebinding path. The image's healthcheck GETs `/healthz` on port 8375 over loopback, which answers in every settings state. With `server.allowed_hosts` empty, the default, any name subflux does not always answer is refused, since an empty list never means every host. A `server.allowed_hosts` entry that does not parse is refused when the settings load. Until you fix `config.yaml` and restart subflux, port 8374 answers the entries that did parse beside an IP address, `localhost` and the passkey and OIDC hosts, and port 8375 only the entries that did parse, so a typo never opens the list to every host and never locks you out of the IP address.

## Passkeys

`auth.passkey_origins` lists the addresses passkeys sign in from, and an empty list, the default, turns passkeys off:

```yaml
auth:
  passkey_origins:
    - https://subflux.example.com
```

Each entry is an `https` address with a host name and no path, `https://localhost` included. Passkeys never run over plain `http`, localhost included, so an `http` entry is refused. A passkey belongs to one host name, its relying party ID: the listed host that every other listed host equals or sits under, so `https://subflux.example.com` and `https://tv.subflux.example.com` together use `subflux.example.com`, and a list with no such host is refused. subflux accepts a passkey only from an address on the list, so a sibling host such as `https://other.example.com` cannot use it.

A deployment reached by IP address cannot use passkeys, because an IP address is not a legal passkey host. Port 8374 answers every listed origin's host with no `server.allowed_hosts` entry.

Changing the list so the relying party ID moves makes the existing passkeys stop working, since each stays bound to the old ID. A save that would leave a user with no way to sign in, such as a user with only passkeys, is refused, and the same holds for turning off password sign-in or OIDC. Add a password or a passkey under the new address first.

## API keys and their permissions

An admin creates API keys for scripts and agents. A key carries the scopes ticked when it was created: `read`, `operate` and `admin`, or none for its owner's full access. No key manages accounts or creates keys, full access included: creating, inviting, disabling and deleting users and creating keys take a person's recent sign-in; `create-user` and `create-key` on the [command line](configuration.md#command-line) also create users and keys, so a stolen key cannot make itself a lasting way in. A temporary password, a second-factor reset and a single sign-on relink come only from the command line.

## Running subflux on the internet

subflux is built for your own network. If you expose it to the internet anyway:

- **Put it behind a reverse proxy that serves HTTPS only, and set HSTS there.** subflux serves plain HTTP, takes no credential over it, and does not send `Strict-Transport-Security` itself, so set that header at the proxy and redirect plain HTTP to HTTPS.
- **List the proxy in `server.trusted_proxies` by its own IP address before exposing it**, and list the public host name in `server.allowed_hosts` unless a passkey origin or the OIDC redirect URL already names it.
- **Create the admin account before you expose it**, with `docker exec subflux /subflux create-user <name> --role admin`.
- **Prefer OIDC, or a forward-auth gate at the proxy**, such as Authelia or Authentik, so a sign-in passes your identity provider's own protections first. With `auth.oidc_auto_provision`, only people whose `groups` claim holds one of `auth.oidc_allowed_groups` get an account; keep that list short. Prometheus scrapes `/metrics` on port 8375, which stays outside the proxy.
- **Use passkeys** for the accounts that have no OIDC, with `auth.passkey_origins` set to the public address.
- **Shorten the session timeouts**, such as `auth.session_idle_timeout: 1h` and `auth.session_absolute_timeout: 24h`, so a stolen session cookie stops working sooner.
- **Know what answers without a login.** On port 8375, `/healthz`, `/readyz` and `/metrics`; never route that port through the proxy. On port 8374, this build serves only a placeholder page, and no sign-in or account endpoint. The rate limits above apply to the sign-in endpoints once a build serves them.

subflux watches for exposure it can see. When a client with a public address reaches it over plain HTTP, through a proxy `server.trusted_proxies` does not list, or with that list empty or refused, admins see a warning in Settings, under Access, for 24 hours after the last such request, and subflux logs it at most once an hour per reason. A save that changes the `server` section clears the warning, so it returns only if the cause remains.

## What the image contains

The image has no shell and no package manager. It runs as the user in your `compose.yaml`, or as `nonroot` (UID 65532) without one. Every pin below is tracked by automated pull requests. The two media libraries are built from source in the image, because no distribution ships them in the shape subflux needs.

| Component | Source |
| --- | --- |
| Base image | `gcr.io/distroless/static-debian13:nonroot`, pinned by digest |
| FFmpeg and ffprobe | built from source at a pinned release tag, statically linked, without network support |
| x264 | built from source at a pinned commit, because upstream publishes no release tags |
| Go modules | `go.mod` and `go.sum` |

Images are published for `amd64` and `arm64`, with cosign signatures and SBOM attestations, which [Checking a signature](https://github.com/cplieger/docs/blob/main/docs/images.md#checking-a-signature) and [Reading the software bill of materials](https://github.com/cplieger/docs/blob/main/docs/images.md#reading-the-software-bill-of-materials) show how to check. The license text of every bundled component is under `/usr/share/licenses/` in the image.
