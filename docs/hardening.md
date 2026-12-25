# Security

For who lets others reach subflux, or wants to know what it can do.

## Who gets in

A fresh app lets nobody in and has no standard password. The first account is made on the server, with `docker exec subflux /subflux call people.first '{"name":"ann"}'`; it prints a code for the first sign-in, after which you set a password and a second factor. Everybody else is invited. Signing in works with a password and a second factor, a passkey, or a login service of your own.

Scripts and assistants get a key each. A key holds only the permissions you tick, never more than your own, and can be withdrawn at any time. Give one that only looks `library.read` and nothing else. `connections.edit` and `subtitles.delete` are grave: a key has them only when ticked by name, and they never work over an unencrypted connection.

Whoever may run a command in the container may do everything. That is meant so: it is the way back when nobody can sign in.

## What is encrypted

Port 8374 is encrypted from the first start, with a certificate the app makes itself. Programs check it with the file `/config/tls-public/bundle.pem`, which holds no secret, under the name `subflux.internal`. Do not switch the check off: whoever stands between then reads the key.

Port 8373 is plain. It serves a proxy on the same machine, and keys without grave permissions from your home network. A sign-in never goes over it.

## A proxy in front

Give the proxy and subflux the same secret, so that the app knows who really asks:

```sh
openssl rand -hex 32 > proxy-secret
```

Set `SUBFLUX_PROXY_SECRET_FILE` to that file and `SUBFLUX_URL` to the address people use. In Caddy:

```caddyfile
subflux.example.org {
    reverse_proxy https://subflux:8374 {
        header_up X-Proxy-Secret {env.SUBFLUX_PROXY_SECRET}
        transport http {
            tls_trust_pool file /certs/subflux.pem
            tls_server_name subflux.internal
        }
    }
}
```

`subflux.pem` is a copy of `bundle.pem`. The app answers to no other name than those it was told.

## Your secrets

The keys of Radarr, Sonarr, Plex, Jellyfin and the sites are stored in `subflux.db`, readable, since the app has to send them: only the user it runs as may open that file. Keep it and its copies like a password. The keys are never shown again, in no answer, no log and no exported settings. When you change the address one of them belongs to, you type it in again: nobody can send your key elsewhere by changing an address. Accounts are sealed with the key in `/config/key`. Keep that folder with your backups: with data and without the key the app does not start.

The log names no path, no key and no film.

## What it asks outside

Radarr, Sonarr, Plex and Jellyfin at the addresses you gave, the sites that are on, and for series `skyhook.sonarr.tv`, the service Sonarr has its lists from: it gets the number of a series at TheTVDB and nothing else. With AnimeTosho or TsukiHime on, also `github.com`, for the map of anime episodes, which is only taken when its record shows that the project itself built it. Each site is reached only under its own names, only encrypted, and never at an address inside your network. What a site sends is limited in size, and an archive that would grow beyond measure is refused.

## The container

The image holds subflux, ffmpeg and ffprobe, and no shell. It needs no privileges:

```yaml
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    tmpfs: ["/tmp"]
```

It must be allowed to write in `/config` and beside your films.
