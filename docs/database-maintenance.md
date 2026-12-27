# Database maintenance

This page covers the two databases subflux keeps, what an update does to them, what to do when one cannot be opened, and how to look at their size. The commands use `/opt/appdata/subflux`, the host folder the example `compose.yaml` mounts at `/config`. Use your own folder if it differs.

## The files

| File | What it holds |
| --- | --- |
| `/config/sqlite-live/subflux.db` | your library as the media sources list it, the locks, the download history, the subtitles subflux manages with the text each had before subflux timed it, and the jobs |
| `/config/accounts.bolt` | the people who sign in, their sessions and API keys, and the security log |

Both have more files beside them while subflux runs, such as `subflux.db-wal`, which holds the newest saves. They belong together, so never move, copy or delete one alone.

**Keep `sqlite-live` out of your backup tool.** A copy made while subflux runs can lack the newest saves, and subflux refuses to open one. Back up the files subflux writes itself with the [`backup` section](configuration.md), which are complete and checked.

The `sqlite-live` folder has to be on a local disk. On a network share, NFS or SMB, SQLite cannot keep the file safe, so subflux does not start there.

## When an update changes the database

An update that needs other tables changes the database at its first start and keeps everything in it. Before it does, it copies the database into `sqlite-live/before`, and the copy stays for 30 days. A start that is cut off in the middle leaves the database as it was, and the next start begins again.

A version older than the one that wrote the database refuses to open it, and changes nothing.

## When a database cannot be opened

A database that cannot be opened stops the start. `docker logs subflux` shows `could not open the state store` for the library or `could not open the accounts`, with one of these reasons:

- `another program has the database open`: a second subflux runs on the same folder. Stop it and start the container again.
- `the database lies on a network share, where it cannot work: move its folder to a local disk`: mount a folder of the host's own disk at `/config`.
- `the database was copied or moved while subflux ran: use a backup` and `the newest saves are missing beside the database`: the files in `sqlite-live` do not belong together. Put back the ones that do, or start over as below.
- `a newer version of subflux wrote the database`: set `image:` in your `compose.yaml` back to the newer version.
- `the disk has no room for a copy of the database`: an update needs free space of about the size of the database. Make room and start again.
- `the database is damaged`: start over as below.

### Start over with an empty library

An empty library fills itself again from your media sources and the files on disk. You lose the locks, the download history, and which subtitles subflux manages. The subtitle files stay on disk, and subflux lists them as not managed. The accounts stay, since they are in a file of their own.

1. Stop the container with `docker compose stop subflux`.
2. Move the folder aside with `mv /opt/appdata/subflux/sqlite-live /opt/appdata/subflux/sqlite-live.$(date +%F)`.
3. Start the container.

### Start over with no accounts

1. Stop the container with `docker compose stop subflux`.
2. Move the file aside with `mv /opt/appdata/subflux/accounts.bolt /opt/appdata/subflux/accounts.bolt.$(date +%F)`.
3. Start the container.
4. Create the owner with `docker exec subflux /subflux create-user <name> --role admin`, which prints the owner's temporary password. If password sign-in is off in the settings subflux runs with, such as with `auth.password_login: false` in `config.yaml`, run `docker exec subflux /subflux enable-password-login` first.
5. Create the other users with `create-user`. Have each user sign in with their temporary password and set their own credential.
6. Make new API keys with `create-key` and replace the old ones in every client.

## When subflux stops by itself

If the disk fails in the middle of a save, nobody can know whether that save is stored. subflux then logs `the state store does not know what it has stored` and ends, and the restart reads what is on the disk. With `restart: unless-stopped` in your `compose.yaml` this needs nothing from you. If it happens again, check the disk.

## Looking at the database

`subflux store` asks the running subflux for the library database's counts and sizes. Run it with `docker exec subflux /subflux store`.

- `subflux store` reads the counts and sizes and changes nothing.
- `subflux store --verify` also reads the whole file for damage and counts the missing subtitles of every title again. On a large library this takes a while.

It prints one JSON object, with no name, stored value or secret in it:

| Field | What it holds |
| --- | --- |
| `Tables` | each table's `Name` and its number of `Rows` |
| `FileBytes`, `FreeBytes`, `LogBytes` | the size of the file, the space in it that is free to use again, and the size of the newest saves beside it |
| `Verified` | whether `--verify` ran |
| `Damage` | with `--verify`, what SQLite found wrong in the file, nothing when it is sound |
| `Miscounted` | with `--verify`, how many titles had a wrong number of missing subtitles, which is right again now |

## Files of older versions

Versions before this one kept everything in `/config/subflux.bolt`, with `subflux.bolt.lock` and copies ending in `.old` beside it, and versions before those in `subflux.db`. subflux never reads or deletes them. Nothing in them is carried over: once the new version has read your library, you can delete them with `sudo rm -f /opt/appdata/subflux/subflux.bolt* /opt/appdata/subflux/subflux*.db*`.
