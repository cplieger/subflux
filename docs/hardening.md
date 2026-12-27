# Security

This page covers logins, the first admin account, HTTPS and its local root, reverse proxies, passkeys, API keys and what the subflux image contains, for readers who expose subflux beyond one machine or audit what they run.

## Logins

Login is on by default. Users sign in with a password, a passkey or OIDC single sign-on, and an admin can create API keys for scripts.

Sign-in attempts are rate-limited. One client address may fail 10 times in 15 minutes, an IPv6 client counting as its whole `/64` network, and one account 100 times an hour from browsers that have not signed in to it before, before further attempts are refused until the oldest failure ages out. A password check uses 19 MiB of memory, and subflux runs at most four at once, so a burst of sign-ins cannot exhaust the host's memory: a sign-in beyond that answers `503 auth_busy`, counts as no failure and can be tried again at once.

`auth.disable_auth: true` turns login off and treats every HTTPS request as an admin; a plain HTTP request is still refused. subflux reads it only at start, so set it in `config.yaml` and restart. It then logs a warning and shows an alert on the web page until you remove the setting. When subflux refuses the sign-in settings at start, login stays on whatever `disable_auth` says, and a `restart_pending` condition says that the `disable_auth: true` in `config.yaml` turns login off at a restart that accepts them. If the auth section does not load at all, that condition shows once a save repairs it.

## The first admin account

Until the first account exists, subflux logs this line at every start:

```text
no account exists yet; the owner is created with `subflux create-user <name> --role admin`, which needs password sign-in on (`subflux enable-password-login`)
```

Run `docker exec subflux /subflux create-user <name> --role admin`. It prints a temporary password, valid for 24 hours and one sign-in, after which the owner sets a password of their own; it is spent at a build that serves a sign-in page. The command reaches subflux through a socket that answers only processes inside the container running as subflux's own user, so run it without `--user`, and this build serves no setup page, so no visitor over the network can create the account. The first admin becomes the owner, and needs password sign-in on, since a password is the owner's way back in when its other methods fail: with password sign-in off in the settings subflux runs with, run `docker exec subflux /subflux enable-password-login` first. While no owner exists, a regular account and a second admin are refused.

If you start over with an empty database, the same command creates the owner again, as [Database maintenance](database-maintenance.md#when-subflux-refuses-to-erase-your-data) explains.

## What subflux checks

- Each subtitle site's address is checked before every fetch, so a site cannot make subflux request a service on your network.
- Saved site passwords, API keys and tokens are left out of every settings answer to the browser. An empty secret field on save keeps the stored value.
- Archive extraction refuses archives that expand far beyond their size.
- Every answer from an outside service is size-capped and checked before use.

A saved secret stays with its entry when its address changes: an admin who points a source or site entry at another URL sends the stored API key or password there. Admin access therefore controls every credential subflux holds, so give the admin role only to people you would trust with them.

## HTTPS and the two ports

subflux serves the web page and the API on two ports, beside port 8375 for `/healthz`, `/readyz` and `/metrics`:

- Port 8374 serves HTTPS only, from the first start. A plain HTTP request to it gets Go's `400` "Client sent an HTTP request to an HTTPS server."
- Port 8373 serves plain HTTP and answers three things. A reverse proxy listed in `server.trusted_proxies` is served as on port 8374. A `GET` or `HEAD` with no body and no credential gets a `308` to the same path and query on port 8374, at the host name or address it was sent to. Every other request is refused before any route runs and before its body is read, and no refusal repeats the credential it carried.

On port 8373, a write, a request with a body, and a request carrying an `Authorization` header or a subflux cookie get 403 `auth_https_required`. A listed proxy's request that lacks exactly one `X-Forwarded-Proto: https` gets the same 403 when it is a write or carries a credential, and 400 `forwarded_proto_required` otherwise. A cookie of any other name is not read. Publish both ports under the numbers they listen on, since the redirect names port 8374.

### The local root and the serving certificate

At its first start subflux creates a root certificate, valid for about ten years, and keeps it with its private key in `/config/tls/root.pem`. It signs the certificate port 8374 serves with that root, and keeps the serving certificate in `/config/tls/leaf.pem`. The folder is mode 0700 and each file 0600, owned by the container's user. subflux never replaces the root by itself.

The serving certificate is valid for 45 days. It names `subflux.internal`, `localhost`, `127.0.0.1`, `::1`, every host in `server.allowed_hosts`, the hosts of `auth.passkey_origins` and, while OIDC is on, the host of `auth.oidc_redirect_url`. subflux issues a new one 15 days before it expires and at every save that changes those hosts, with no restart. A new certificate is served from the next connection, so no open connection drops. If writing it to `leaf.pem` fails, the running listener still serves it, and the `tls_leaf_file_unwritten` condition reports the failed write: check that the container's user can write `/config/tls` and replace `leaf.pem`. subflux tries the write again each time it issues a certificate. `subflux.internal` is a fixed name no public DNS resolves, so a client can send and verify it whatever address it reaches subflux at.

### The trust bundle

subflux writes the root's certificate, with no key, to `/config/tls-public/bundle.pem` at mode 0644. Point a reverse proxy and every local client at this file, and have it trust every certificate the file holds. Pin the root or trust the bundle, never the serving certificate, whose fingerprint changes at every re-issue. A proxy never needs `root.pem`, which holds the root's key. Copy the bundle to a proxy on another machine, since it holds no secret. Never add it to a device's or a browser's trust store: a root trusted there can vouch for any site that device visits.

### Break-glass: reaching subflux with no proxy

With the proxy down, open the address form, `https://<host address>:8374`, such as `https://192.0.2.10:8374`. Before you type anything past the browser's certificate warning, compare the SHA-256 fingerprint the browser shows with the `serving:` line of `docker exec subflux /subflux fingerprint`. Compare again after each re-issue, since the serving fingerprint changes each time. `http://<host address>:8373` redirects there.

Use the address and not a host name. subflux sends `Strict-Transport-Security` on every HTTPS answer, and a browser that holds that policy for a host name changes `http://<name>:8373` to `https://<name>:8373`, keeping the port, so it never reaches the redirect. No such policy ever matches an IP address.

### Each way in

| Way in | URL | What the client trusts |
| --- | --- | --- |
| Through a reverse proxy | the proxy's public name, such as `https://subflux.example.com` | the proxy's own certificate |
| A client that trusts the bundle | `https://127.0.0.1:8374` with the TLS server name `subflux.internal`, or `https://subflux:8374` from a container on subflux's network with `subflux` in `server.allowed_hosts` | `/config/tls-public/bundle.pem` |
| Break-glass | `https://<host address>:8374` | the serving fingerprint, compared by hand |
| Plain HTTP | `http://<host address>:8373` | nothing, since it only redirects to the break-glass URL |

### Keeping the root safe

`/config/tls/root.pem` holds the root's private key. Back it up apart from your other data, and keep `/config/tls` out of every share and every copy you give away. subflux's scheduled database copies never include it. If it is lost, subflux tries to create a new root at its next start; once it does, update the proxies and clients that verify the old root; while a candidate root is staged it refuses to start instead, as [Rotating the root](#rotating-the-root) explains. To restore the copy, stop subflux, put it back as `/config/tls/root.pem`, owned by the container's user at mode 0600, and start subflux. subflux refuses to start on a `root.pem` that is a symlink or has another owner.

A file in `/config/tls` whose name holds `.refused-` is one subflux refused and moved aside after a failed write. It never reads that file again. Inspect it and remove it.

### Rotating the root

In the root's last 90 days subflux logs a warning and raises the `tls_root_expiring` condition, which the `SubfluxTLSRootExpiring` alert pages for. `subflux_tls_root_expiry_seconds` gives the time left at every scrape. Rotate the root in two phases, so every proxy and client trusts the new root before it signs anything:

1. **Stage.** Run `docker exec subflux /subflux stage-root`. subflux creates a new root, writes it as `/config/tls/root.candidate.pem` and adds its certificate to `/config/tls-public/bundle.pem` beside the live root's. The live root keeps signing. The command prints the `root:` and `serving:` lines and a `candidate:` line with the new root's fingerprint. Run it again and it prints the same candidate.
2. **Distribute.** Give every proxy and local client the bundle as it is now, holding both roots. Each still connects, since the live root is in it.
3. **Compare.** For the copy of the bundle each proxy and client trusts, compare the SHA-256 fingerprints of the two certificates it holds with the `root:` and `candidate:` lines, read on the host and carried to that machine by another channel than the one the bundle travelled. `while openssl x509 -noout -fingerprint -sha256 2>/dev/null; do :; done < bundle.pem` prints a `Fingerprint=` line for each certificate in the bundle; one must match the `root:` line and the other the `candidate:` line.
4. **Activate.** Run `docker exec subflux /subflux activate-root <candidate>`, with the fingerprint from the `candidate:` line. subflux makes the candidate the root, serves a certificate it signed from the next connection, removes `root.candidate.pem` and leaves only the new root in the bundle. It prints the new `root:` and `serving:` lines. Back up the new `/config/tls/root.pem` at once. If the command fails partway, run it again with the same fingerprint and it finishes.
5. **Drop the old root.** Once every proxy and client has reconnected under a certificate the new root signed, give each the bundle as it is now, which holds the new root alone, and delete the copy of the old `root.pem`.

When subflux finds that the staged candidate does not load, it raises the `tls_candidate_root_invalid` condition: restore a loadable copy of the same candidate if you have one, which keeps its fingerprint; otherwise remove the file and run `stage-root` again. `activate-root` refuses with `root_refused` a fingerprint other than the staged candidate's, and, when no candidate is staged, any fingerprint but the live root's. If `root.pem` is gone while a candidate is staged, subflux refuses to start: restore your copy of `root.pem`, or rename `root.candidate.pem` to `root.pem` if it loads, which makes the candidate the root, or remove it for a new root. Either of the last two costs every proxy and client a re-pin. A `root_refused` answer and that start refusal name the key files and fingerprints the state holds.

## Running behind a reverse proxy

Two setups work, chosen by where the proxy runs. In both, list the host name the proxy forwards in `server.allowed_hosts`, unless a passkey origin or the OIDC redirect URL already names it.

**A proxy in a container on subflux's host** reaches `http://subflux:8373`. Give it one fixed address on a network it shares with subflux, for Docker a fixed `ipv4_address`, and list that address in `server.trusted_proxies`:

```yaml
server:
  trusted_proxies:
    - 198.51.100.7
```

subflux then reads the real client address from that proxy's `X-Forwarded-For` header, right to left, and uses it for the security log, the login rate limit, the session record and the access log. A request counts as HTTPS only when it comes from the listed address with exactly one `X-Forwarded-Proto: https`, which the proxy must set itself, replacing any its client sent. Caddy does. The hop from the proxy to subflux is plain HTTP that never leaves the host, but another container on a shared network can read it. To close that, give the proxy and subflux a network of their own, or use the second setup.

**A proxy on another machine, or on the host outside any container,** reaches `https://<subflux host address>:8374`, or `https://127.0.0.1:8374` from the host itself. Outside a container it would reach port 8373 from the Docker network's gateway address, which every other client can arrive from too. It trusts `/config/tls-public/bundle.pem` with verification on, sends `subflux.internal` as the TLS server name and checks the certificate against that name. It stays out of `server.trusted_proxies`, so subflux logs and rate-limits by the proxy's address. These are the settings for common proxies:

| Proxy | Upstream TLS settings |
| --- | --- |
| Caddy | in `reverse_proxy https://192.0.2.10:8374`, a `transport http` block with `tls_server_name subflux.internal` and `tls_trust_pool file /path/to/bundle.pem` |
| nginx | `proxy_pass https://192.0.2.10:8374`, with `proxy_ssl_verify on`, `proxy_ssl_trusted_certificate /path/to/bundle.pem`, `proxy_ssl_server_name on` and `proxy_ssl_name subflux.internal` |
| Traefik | a `serversTransport` with `serverName: subflux.internal` and `rootCAs` listing `/path/to/bundle.pem` |
| HAProxy | `server subflux 192.0.2.10:8374 ssl verify required ca-file /path/to/bundle.pem sni str(subflux.internal) verifyhost subflux.internal` |

Each `server.trusted_proxies` entry is an address or a network such as `172.18.0.0/16`. Every machine in a listed network can claim to be any visitor, so list the proxy's own address where you can give it a fixed one. A network never covers the host's own addresses and its default gateways, since with Docker's port publishing every client can arrive from the gateway. One of those counts only when you list it by itself. Whoever reaches the published port can then name any client address, so do that only while port 8373 cannot be reached from the internet. In a listed network, a request with no forwarding header counts as its sender's own, so list a proxy that writes none, such as nginx without `proxy_set_header`, by its own address. A save that changes the list is refused when an entry is neither an address nor a network, or covers every address, as `0.0.0.0/0` does. An entry like that already in `config.yaml` is left out, the others still count, and the `trusted_proxies_refused` condition names its position. Leave `server.trusted_proxies` empty, the default, when no proxy runs in a container on subflux's host. The direct peer is then used and `X-Forwarded-For` is ignored.

List a container proxy before you expose subflux. Port 8373 treats an unlisted proxy's requests as its own: it redirects reads, refuses every sign-in, and the security log and rate limit see the proxy's address instead of the client's.

Never serve an app you do not trust at the host name subflux is reached at, on any port, since a browser sends subflux's cookies to every port of that name.

### Upgrading a proxy set up for an earlier build

An earlier build served plain HTTP on port 8374, so a proxy pointed at `http://subflux:8374`. That upstream now gets Go's 400. Move it:

- A proxy in a container on subflux's host moves to `http://subflux:8373`, from its one fixed address, which stays in `server.trusted_proxies`.
- A proxy on the host outside any container moves to `https://127.0.0.1:8374`.
- A proxy on another machine moves to `https://<subflux host address>:8374`.

The last two trust `/config/tls-public/bundle.pem`, verify the TLS server name `subflux.internal`, and leave `server.trusted_proxies`.

## Blocking DNS rebinding

Ports 8373 and 8374 answer an IP address, `localhost`, the hosts of `auth.passkey_origins` and, while OIDC is on, the host of `auth.oidc_redirect_url`, and the exact host names `server.allowed_hosts` lists, each with an optional port. A request whose `Host` header is none of these is refused with 403 `host_not_allowed` before it reaches any page or API route. A request on an allowed host whose path is not in its canonical spelling, such as `//settings`, `/api/./jobs` or a segment that decodes to `..`, is refused with 400 `non_canonical_path`. Port 8375, which serves only `/healthz`, `/readyz` and `/metrics`, answers every IP address, `localhost` and the listed names, but no other name; to keep it private, set `OPS_LISTEN_ADDR` to `127.0.0.1:8375` or do not publish the port:

```yaml
server:
  allowed_hosts:
    - nas.lan
    - subflux
```

This closes a gap the cross-origin check leaves open. In a DNS rebinding attack, a malicious page makes its own host name resolve to subflux's address. The browser's request then carries the attacker's name in both `Origin` and `Host`, they agree, and the cross-origin check lets it through. Only an exact `Host` check stops it. An IP address names no one's domain, so admitting every one opens no rebinding path. The image's healthcheck GETs `/healthz` on port 8375 over loopback, which answers in every settings state. With `server.allowed_hosts` empty, the default, any name subflux does not always answer is refused, since an empty list never means every host. A `server.allowed_hosts` entry that does not parse is refused when the settings load. Until you fix `config.yaml` and restart subflux, ports 8373 and 8374 answer the entries that did parse beside an IP address, `localhost` and the passkey and OIDC hosts, and port 8375 the entries that did parse beside an IP address and `localhost`, so a typo never opens the list to every host and never locks you out of the IP address.

## Passkeys

`auth.passkey_origins` lists the addresses passkeys sign in from, and an empty list, the default, turns passkeys off:

```yaml
auth:
  passkey_origins:
    - https://subflux.example.com
```

Each entry is an `https` address with a host name and no path, `https://localhost` included. Passkeys never run over plain `http`, localhost included, so an `http` entry is refused. A passkey belongs to one host name, its relying party ID: the listed host that every other listed host equals or sits under, so `https://subflux.example.com` and `https://tv.subflux.example.com` together use `subflux.example.com`, and a list with no such host is refused. subflux accepts a passkey only from an address on the list, so a sibling host such as `https://other.example.com` cannot use it.

A deployment reached by IP address cannot use passkeys, because an IP address is not a legal passkey host. Ports 8373 and 8374 answer every listed origin's host with no `server.allowed_hosts` entry.

Changing the list so the relying party ID moves makes the existing passkeys stop working, since each stays bound to the old ID. A save that would leave a user with no way to sign in, such as a user with only passkeys, is refused, and the same holds for turning off password sign-in or OIDC. Add a password or a passkey under the new address first.

## API keys and their permissions

An admin creates API keys for scripts and agents. A key carries the scopes ticked when it was created: `read`, `operate` and `admin`, or none for its owner's full access. No key manages accounts or creates keys, full access included: creating, inviting, disabling and deleting users and creating keys take a person's recent sign-in; `create-user` and `create-key` on the [command line](configuration.md#command-line) also create users and keys, so a stolen key cannot make itself a lasting way in. A temporary password, a second-factor reset and a single sign-on relink come only from the command line.

## Running subflux on the internet

subflux is built for your own network. If you expose it to the internet anyway:

- **Put it behind a reverse proxy that serves HTTPS only**, and redirect plain HTTP to HTTPS there. subflux sends `Strict-Transport-Security: max-age=31536000` on every answer to a request that counts as HTTPS, through the proxy included, and on no other. Add `includeSubDomains` at the proxy if you want it.
- **Set the proxy up as [Running behind a reverse proxy](#running-behind-a-reverse-proxy) says before exposing it**, and list the public host name in `server.allowed_hosts` unless a passkey origin or the OIDC redirect URL already names it.
- **Create the admin account before you expose it**, with `docker exec subflux /subflux create-user <name> --role admin`.
- **Prefer OIDC, or a forward-auth gate at the proxy**, such as Authelia or Authentik, so a sign-in passes your identity provider's own protections first. Set `auth.oidc_allowed_groups`, so only people whose `groups` claim holds one of its entries can sign in by OIDC, and keep that list short. A person you take out of the group is refused at their next OIDC sign-in. Their open sessions, their API keys and a password or passkey of their own keep working, so disable their account in subflux to end those too. Prometheus scrapes `/metrics` on port 8375, which stays outside the proxy.
- **Use passkeys** for the accounts that have no OIDC, with `auth.passkey_origins` set to the public address.
- **Shorten the session timeouts**, such as `auth.session_idle_timeout: 1h` and `auth.session_absolute_timeout: 24h`, so a stolen session cookie stops working sooner.
- **Know what answers without a login.** On port 8375, `/healthz`, `/readyz` and `/metrics`; never route that port through the proxy. On port 8374, this build serves only a placeholder page, and no sign-in or account endpoint. On port 8373, the redirect and the refusals [above](#https-and-the-two-ports). The rate limits above apply to the sign-in endpoints once a build serves them.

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
