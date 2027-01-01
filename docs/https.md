# HTTPS and reverse proxies

This page covers the two ports of subflux, the certificate it makes itself, and how to put a reverse proxy in front. It is for readers who saw a browser warning, or who want to reach subflux by a name of their own.

## The two ports

subflux serves its page and the API on two ports, beside port 29311 for `/healthz`, `/readyz` and `/metrics`:

- Port 29310 serves HTTPS only, from the first start. A plain HTTP request to it gets Go's `400` "Client sent an HTTP request to an HTTPS server."
- Port 29312 serves plain HTTP and answers three things. A reverse proxy listed in `trusted_proxies` is served as on port 29310. A `GET` or `HEAD` with no body and no credential gets a `308` to the same path and query on port 29310, at the host name or address it was sent to. Every other request is refused before any route runs and before its body is read, and no refusal repeats the credential it carried.

On port 29312, a write, a request with a body, and a request carrying an `Authorization` header or a subflux cookie get 403 `auth_https_required`. A listed proxy's request that lacks exactly one `X-Forwarded-Proto: https` gets the same 403 when it is a write or carries a credential, and 400 `forwarded_proto_required` otherwise. A cookie of any other name is not read. Publish both ports under the numbers they listen on, since the redirect names port 29310.

## The local root and the serving certificate

At its first start subflux creates a root certificate, valid for about ten years, and keeps it with its private key in `/data/tls/root.pem`. It signs the certificate port 29310 serves with that root, and keeps the serving certificate in `/data/tls/leaf.pem`. The folder is mode 0700 and each file 0600, owned by the container's user. subflux never replaces the root by itself.

The serving certificate is valid for 45 days. It names `subflux.internal`, `localhost`, `127.0.0.1`, `::1`, the host of `address` and every host in `names`. subflux issues a new one 15 days before it expires and at every save that changes those hosts, with no restart. A new certificate is served from the next connection, so no open connection drops. If writing it to `leaf.pem` fails, the running listener still serves it, and the `tls_leaf_file_unwritten` condition reports the failed write: check that the container's user can write `/data/tls` and replace `leaf.pem`. subflux tries the write again each time it issues a certificate. `subflux.internal` is a fixed name no public DNS resolves, so a client can send and verify it whatever address it reaches subflux at.

## The trust bundle

subflux writes the root's certificate, with no key, to `/data/tls-public/bundle.pem` at mode 0644. Point a reverse proxy and every local client at this file, and have it trust every certificate the file holds. Pin the root or trust the bundle, never the serving certificate, whose fingerprint changes at every re-issue. A proxy never needs `root.pem`, which holds the root's key. A proxy on another machine needs a copy. It holds no secret, but the proxy will trust whoever made it. So compare the copy with the `root:` line of `docker exec subflux /subflux admin fingerprint`, read on the Docker host, before you use it: `openssl x509 -noout -fingerprint -sha256 -in bundle.pem` prints the fingerprint of the copy. Never add it to a device's or a browser's trust store: a root trusted there can vouch for any site that device visits.

## Reaching subflux with no proxy

With the proxy down, open the address form, `https://<host address>:29310`, such as `https://192.0.2.10:29310`. Before you type anything past the browser's certificate warning, compare the SHA-256 fingerprint the browser shows with the `serving:` line of `docker exec subflux /subflux admin fingerprint`. Compare again after each re-issue, since the serving fingerprint changes each time. `http://<host address>:29312` redirects there.

Use the address and not a host name. subflux sends `Strict-Transport-Security` on every HTTPS answer, and a browser that holds that policy for a host name changes `http://<name>:29312` to `https://<name>:29312`, keeping the port, so it never reaches the redirect. No such policy ever matches an IP address.

## Each way in

| Way in | URL | What the client trusts |
| --- | --- | --- |
| Through a reverse proxy | the proxy's public name, such as `https://subflux.example.com` | the proxy's own certificate |
| A client that trusts the bundle | `https://127.0.0.1:29310` with the TLS server name `subflux.internal`, or `https://subflux:29310` from a container on subflux's network with `subflux` in `names` | `/data/tls-public/bundle.pem` |
| By its IP address | `https://<host address>:29310` | the serving fingerprint, compared by hand |
| Plain HTTP | `http://<host address>:29312` | nothing, since it only redirects to the address above |

## Keeping the root safe

`/data/tls/root.pem` holds the root's private key. Back it up apart from your other data, and keep `/data/tls` out of every share and every copy you give away. subflux's scheduled database copies never include it. If it is lost, subflux creates a new root at its next start, and you update the proxies and clients that verify the old one. While a candidate root is staged it refuses to start instead, as [Rotating the root](#rotating-the-root) explains. To restore the copy, stop subflux, put it back as `/data/tls/root.pem`, owned by the container's user at mode 0600, and start subflux. subflux refuses to start on a `root.pem` that is a symlink or has another owner.

A file in `/data/tls` whose name holds `.refused-` is one subflux refused and moved aside after a failed write. It never reads that file again. Inspect it and remove it.

## Rotating the root

In the root's last 90 days subflux logs a warning and raises the `tls_root_expiring` condition, which the `SubfluxTLSRootExpiring` alert pages for. `subflux_tls_root_expiry_seconds` gives the time left at every scrape. Rotate the root in two phases, so every proxy and client trusts the new root before it signs anything:

1. **Stage.** Run `docker exec subflux /subflux admin stage-root`. subflux creates a new root, writes it as `/data/tls/root.candidate.pem` and adds its certificate to `/data/tls-public/bundle.pem` beside the live root's. The live root keeps signing. The command prints the `root:` and `serving:` lines and a `candidate:` line with the new root's fingerprint. Run it again and it prints the same candidate.
2. **Distribute.** Give every proxy and local client the bundle as it is now, holding both roots. Each still connects, since the live root is in it.
3. **Compare.** For the copy of the bundle each proxy and client trusts, compare the SHA-256 fingerprints of the two certificates it holds with the `root:` and `candidate:` lines, read on the host and carried to that machine by another channel than the one the bundle travelled. `while openssl x509 -noout -fingerprint -sha256 2>/dev/null; do :; done < bundle.pem` prints a `Fingerprint=` line for each certificate in the bundle. One must match the `root:` line and the other the `candidate:` line.
4. **Activate.** Run `docker exec subflux /subflux admin activate-root <candidate>`, with the fingerprint from the `candidate:` line. subflux makes the candidate the root, serves a certificate it signed from the next connection, removes `root.candidate.pem` and leaves only the new root in the bundle. It prints the new `root:` and `serving:` lines. Back up the new `/data/tls/root.pem` at once. If the command fails partway, run it again with the same fingerprint and it finishes.
5. **Drop the old root.** Once every proxy and client has reconnected under a certificate the new root signed, give each the bundle as it is now, which holds the new root alone, and delete the copy of the old `root.pem`.

When subflux finds that the staged candidate does not load, it raises the `tls_candidate_root_invalid` condition. Restore a loadable copy of the same candidate if you have one, which keeps its fingerprint. Otherwise remove the file and run `admin stage-root` again. `admin activate-root` refuses with `root_refused` a fingerprint other than the staged candidate's, and, when no candidate is staged, any fingerprint but the live root's. If `root.pem` is gone while a candidate is staged, subflux refuses to start: restore your copy of `root.pem`, or rename `root.candidate.pem` to `root.pem` if it loads, which makes the candidate the root, or remove it for a new root. Either of the last two costs every proxy and client a re-pin. A `root_refused` answer and that start refusal name the key files and fingerprints the state holds.

## Running behind a reverse proxy

Two setups work, chosen by where the proxy runs. In both, save the public address as `address` first, as [Give subflux its address](hardening.md#give-subflux-its-address) shows. Until then subflux refuses that name, so set it up by its IP address before you point the proxy at it.

**A proxy in a container on subflux's host** reaches `http://subflux:29312`. Give it a fixed address on a network it shares with subflux, for Docker a fixed `ipv4_address`, and list that address in `trusted_proxies`. Where it cannot have one, list the network:

```json
{"value": {"address": "https://subflux.example.com", "names": [], "trusted_proxies": ["198.51.100.7"]}}
```

subflux then reads the real client address from that proxy's `X-Forwarded-For` header, right to left, and uses it for the security log, the login rate limit, the session record and the access log. A request counts as HTTPS only when it comes from the listed address with exactly one `X-Forwarded-Proto: https`, which the proxy must set itself, replacing any its client sent. Caddy does. The hop from the proxy to subflux is plain HTTP that never leaves the host, but another container on a shared network can read it. To close that, give the proxy and subflux a network of their own, or use the second setup.

**A proxy on another machine, or on the host outside any container,** reaches `https://<subflux host address>:29310`, or `https://127.0.0.1:29310` from the host itself. Outside a container it would reach port 29312 from the Docker network's gateway address, which every other client can arrive from too. It trusts `/data/tls-public/bundle.pem` with verification on, sends `subflux.internal` as the TLS server name and checks the certificate against that name. It stays out of `trusted_proxies`, so subflux logs and rate-limits by the proxy's address. These are the settings for common proxies:

| Proxy | Upstream TLS settings |
| --- | --- |
| Caddy | in `reverse_proxy https://192.0.2.10:29310`, a `transport http` block with `tls_server_name subflux.internal` and `tls_trust_pool file /path/to/bundle.pem` |
| nginx | `proxy_pass https://192.0.2.10:29310`, with `proxy_ssl_verify on`, `proxy_ssl_trusted_certificate /path/to/bundle.pem`, `proxy_ssl_server_name on` and `proxy_ssl_name subflux.internal` |
| Traefik | a `serversTransport` with `serverName: subflux.internal` and `rootCAs` listing `/path/to/bundle.pem` |
| HAProxy | `server subflux 192.0.2.10:29310 ssl verify required ca-file /path/to/bundle.pem sni str(subflux.internal) verifyhost subflux.internal` |

Each `trusted_proxies` entry is an address or a network such as `172.18.0.0/16`. Every machine in a listed network can claim to be any visitor, so list the proxy's own address where you can give it a fixed one. A network never covers the host's own addresses and its default gateways, since with Docker's port publishing every client can arrive from the gateway. One of those counts only when you list it by itself. Whoever reaches the published port can then name any client address, so do that only while port 29312 cannot be reached from the internet. subflux warns with `proxy_is_gateway` when you save such an entry. A proxy on the host itself is safer on port 29310, and needs no entry. In a listed network, a request with no forwarding header counts as its sender's own, so list a proxy that writes none, such as nginx without `proxy_set_header`, by its own address. A save is refused when an entry is neither an address nor a network, or covers every address, as `0.0.0.0/0` does. Leave `trusted_proxies` empty, the default, when no proxy runs in a container on subflux's host. The direct peer is then used and `X-Forwarded-For` is ignored.

List a container proxy before you expose subflux. Port 29312 treats an unlisted proxy's requests as its own: it redirects reads, refuses every sign-in, and the security log and rate limit see the proxy's address instead of the client's.

Never serve an app you do not trust at the host name subflux is reached at, on any port, since a browser sends subflux's cookies to every port of that name.

## Host names subflux answers for

Ports 29312 and 29310 answer an IP address, `localhost`, the host of `address`, and the hosts in `names`. Port 29311 answers the same. Any other name in a request's `Host` header is refused with 403 `host_not_allowed`, before anything else is read.

This stops DNS rebinding. In that attack, a page on the internet makes its own host name point at subflux. The browser then sends that name as both the page's origin and the host, so a check that compares the two sees nothing wrong. Only a list of known names stops it. An IP address belongs to no page, so it is safe to answer.

A request on a known host whose path is not in its plain spelling, such as `//settings` or `/api/./jobs`, is refused too.
