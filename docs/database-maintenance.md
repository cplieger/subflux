# Database maintenance

This page covers the two databases subflux keeps, their backups, what an update does to them, what to do when one cannot be opened, and how to look at their size. The commands use `/opt/appdata/subflux`, the host folder the example `compose.yaml` mounts at `/data`. Use your own folder if it differs.

## The files

| File | What it holds |
| --- | --- |
| `/data/sqlite-live/subflux.db` | your library as the media sources list it, the locks, the download history, the subtitles subflux manages with the text each had before subflux timed it, the jobs, and all settings but those of the sign-in |
| `/data/sqlite-live/accounts.db` | the people who sign in, their sessions and API keys, how subflux is reached, and the security log |

Both databases have more files beside them while subflux runs, such as `subflux.db-wal`, which holds the newest saves. They belong together, so never move, copy or delete one alone.

**Keep `sqlite-live` out of your backup tool.** A copy made while subflux runs can lack the newest saves, and subflux refuses to open one. Save the [backups](#backups) subflux makes instead.

The `sqlite-live` folder has to be on a local disk. On a network share, NFS or SMB, SQLite cannot keep the file safe, so subflux does not open it there. When nothing is mounted at `/data`, a new subflux ends at its start with `the data folder is not mounted`.

## Backups

subflux makes a backup of both databases every night, into `/data/backups`, and keeps the newest 7 of each. The [`backups` section](configuration.md#backups) changes the hour and the number. While nobody can sign in or the [key file](#when-the-key-file-is-gone) is not in its place, every backup stays, and for 24 hours after that. Nobody can sign in until somebody has made the first account, and while the accounts cannot be read. subflux notes that in `keep-all.json` beside the databases. Each one is a file such as `subflux-20270115T010000Z.db` or `subflux-accounts-20270115T010000Z.db`, named after its time in UTC, and was read back and compared before it counts. Copy the folder to another machine with your own backup tool, and leave out names that begin with `.partial-`.

A backup holds the locks, the download history, the subtitles subflux manages and the list of your titles. It also holds the settings, and the names of the people who sign in. It leaves out what subflux finds again by itself, such as the tracks inside each video.

**No backup holds a password, a key or a token,** of you or of a service. So keep a copy of `/data/keys` and of `/data/tls/root.pem` in another safe place. [When the key file is gone](#when-the-key-file-is-gone) says what happens without the first.

Whoever has the right `settings` chooses the folder, the hour and the number, an API key too. To bring a backup back, to delete one and to keep fewer is for a person who may manage users and has just signed in.

The calls below come from two pages. `api` and its key are those of [Set up subflux with commands](setup.md), and `person` is somebody signed in who may manage users, as in [Give subflux its address](hardening.md#give-subflux-its-address).

### Make one now

A key with the right `settings` starts a backup, once in 5 minutes. That suits a script that updates subflux:

```bash
api -X POST "$url/backups/make"
```

The answer names the attempt. `api "$url/backups/attempts/<attempt>"` has `ended` once it is over, and `failed` says why there is none.

### Send them to another folder

1. Mount the folder below `/backups` in your compose file. A network share is fine:

   ```yaml
       volumes:
         - "/mnt/nas/subflux:/backups/nas"
   ```

2. Start the container again with `docker compose up -d subflux`.
3. Choose the folder by its name. `api "$url/backups/folders"` lists the names.

   ```bash
   api --json '{"folder": "nas"}' "$url/backups/move"
   ```

The backups that are there already stay where they are. subflux remembers the folder in `/data/backups` and not in its database, so it still finds your backups after the database is lost. When the share is away, no backup is made anywhere else, and the condition `backup_folder_gone` says so.

### Bring one back

This replaces everything people have saved since that backup, and subflux starts again for it.

1. List the backups with `person "$url/backups/runs"`. Each has its time, its size and how many titles, locks, subtitles and people are in it.
2. Bring one back by its `run`:

   ```bash
   person --json '{"run": "<run>"}' "$url/backups/restore"
   ```

3. Wait until subflux answers again. `change` in `person "$url/backups/state"` then has an `ended`. A `refused` beside it says why nothing was changed.

`asks` beside a backup in the list has what you have to agree to first: `other_store` for a backup of another subflux in the same folder or of databases that are gone, or `today_unreadable:subflux` when the library of today cannot be read, so that what only it has is lost. Send the words along: `{"run": "<run>", "agreed": ["today_unreadable:subflux"]}`. Without them the call answers `backup_not_agreed`.

### Say that the settings are right

After a restore, subflux deletes no old backup until you have looked at the settings. The number of backups to keep does not come back with a restore: it is the one of today, or 7 where the databases were gone. `offered` in `person "$url/settings/backups"` has the one of the backup. Set yours first. Then take the `tag` of `person "$url/settings/sections"` and say that the settings are right:

```bash
person -X POST -H 'If-Match: "<tag>"' "$url/settings/confirm"
```

[When the databases are gone](#when-the-databases-are-gone), this also says that you go on without them.

The databases of today stay for 30 days. `person "$url/backups/replaced"` lists them, and `backups/back` returns to one. Everybody stays signed in, and nobody gets a password or a right back that was taken away since.

### Bring one back while subflux is stopped

Use these commands when a database does not open, or when nobody can sign in:

1. Look that `/data/keys/subflux.key` is in its place, or [the stop loses the key](#when-the-key-file-is-gone). Then stop the container with `docker compose stop subflux`.
2. List the backups with `docker compose run --rm subflux store backups`. A new subflux backs up its own empty databases at its first start, so on a new installation take one from before that.
3. Bring one back with `docker compose run --rm subflux store restore <name>`. Name the one of `subflux` alone, unless the accounts are lost too. If the file of today is damaged, the command says so and names what to add, such as `--without-today=accounts`. It ends with the settings that count from the next start on, so you see what has changed back. No password or key is among them, and neither are your sources and media servers: look at those after the start.
4. Start the container with `docker compose start subflux`. It reads each media source again with a full scan.
5. [Say that the settings are right](#say-that-the-settings-are-right). Until then no old backup is deleted.

Everything saved since that backup is then no longer in the database. A stored key stays where its address is still the same, and the others are asked for again: `api "$url/sources"` and `api "$url/settings/sections"` from [Set up subflux with commands](setup.md) say which. A backup of the accounts never brings back a person, a right or a password that you have changed since. On a new installation, or in place of a damaged file, it brings the names back with nobody allowed in, and `admin setup-token` prints the code for the first account. The replaced database stays for 30 days, and `store back` returns to it. `docker compose run --rm subflux store help` lists all commands, which also check the database, make a backup and start over with an empty one.

## When an update changes the database

An update that needs other tables changes the database at its first start and keeps everything in it. Before it does, it copies the database into `sqlite-live/before`, and the copy stays for 30 days. A start that is cut off in the middle leaves the database as it was, and the next start begins again.

A version older than the one that wrote the database refuses to open it, and changes nothing.

## When a database cannot be opened

When `subflux.db` alone is damaged or missing, people sign in as before after about half a minute, and an admin [brings a backup back](#bring-one-back). `person "$url/status"` has the condition `store_unreadable` with the `reason`. Every other call and page answers with the reason, and nothing is searched. subflux deletes no backup meanwhile. It starts again by itself after the restore, and also once somebody has put the files right by hand. The healthcheck fails until then, and `/readyz` answers `200`, so a proxy goes on sending people to subflux.

While the accounts cannot be opened, or neither database can, nobody can sign in and nothing is searched. The page and every API call answer with the reason, the healthcheck fails, and `docker logs subflux` shows `store.file.open_failed` with the same reason. subflux tries again every 30 seconds and goes on by itself once the database opens. Two things end the container instead: `another program has the database open`, and TLS certificates that cannot be opened or written, such as on a disk that is full. The log names each.

`could not open the accounts` means `accounts.db`, and `could not open the state store` means `subflux.db`. The reasons and what to do:

- `another program has the database open`: a second subflux runs on the same folder. Stop it and start the container again.
- `the database lies on a network share, where it cannot work: move its folder to a local disk`: mount a folder of the host's own disk at `/data`.
- `the database was copied or moved while subflux ran`: if the file that ends in `-wal` lies beside it, both belong together. Stop the container and run `docker compose run --rm subflux store confirm subflux`, or `accounts` for the other one. Otherwise bring a [backup](#backups) back.
- `the newest saves are missing beside the database`: put back the very file that ended in `-wal`, and never an older one. If somebody has opened the database with another program, the saves are in it already: run `docker compose run --rm subflux store confirm subflux --without-log`. Otherwise bring a [backup](#backups) back.
- `the database's file is missing, and its newest saves are still beside it`: put the very file back. An older copy or a backup does not fit those saves. Only if the file is lost, move the one that ends in `-wal` to another folder, and bring a [backup](#backups) back.
- `another build of subflux wrote the database`: an update before version 1.0 can need a new database, and says so in its release notes. [Start over](#start-over-with-an-empty-library), or set `image:` in your `compose.yaml` back to the version you had.
- `a newer version of subflux wrote the database`: set `image:` in your `compose.yaml` back to the newer version. A backup does not help here.
- `the disk has no room for a copy of the database`: an update needs free space of about the size of the database. Make room and start again.
- With the reason `no_access`, `full` or `read_only` the data is as it was, and needs no backup. Give the folder to the user that subflux runs as, make room on the disk, or mount the folder so that subflux can write to it. With `next_start`, start the container again.
- `the database is damaged` or `the database's file is missing`: bring a [backup](#backups) back, or start over as below.
- `the data folder is not in its place, so nothing can be saved`: the folder was deleted or its disk went away while subflux ran. Bring the disk back, and everything saved before is there again. If somebody has deleted the folder, bring a [backup](#backups) back. Nothing after that moment counted as saved.

### Start over with an empty library

You lose the settings, the media sources and servers, the subtitle sites, the locks, the download history, and which subtitles subflux manages. The subtitle files stay on disk, and subflux lists them as not managed. The accounts stay, since they are in a file of their own. If you have a [backup](#backups), bring that back instead.

1. Stop the container with `docker compose stop subflux`.
2. Run `docker compose run --rm subflux store reset subflux`. What was there stays for 30 days, and `store back` returns to it.
3. Start the container.
4. Set it up again from [step 3 of the setup](setup.md#3-create-an-api-key) on. The library then fills itself from your media sources and the files on disk.

### Start over with no accounts

You do not need this when somebody has forgotten a password: `docker exec subflux /subflux admin temporary-password <name>` prints one that works once.

1. Stop the container with `docker compose stop subflux`.
2. Run `docker compose run --rm subflux store reset accounts`. What was there stays for 30 days, and `store back` returns to it.
3. Start the container.
4. Create the owner again as [Set up subflux with commands](setup.md#2-create-your-account) shows, and then the other people.
5. Make new API keys and replace the old ones in every program that uses one. Set how subflux is reached again too.

## When the key file is gone

`/data/keys/subflux.key` holds the key that encrypts the stored passwords and API keys. When it is missing at a start, subflux makes no new one, since the stored values need the old one. It goes on with everything that needs none of them, and the health check, the condition `key_file_missing` and the log say so. Your sources, media servers and subtitle sites then rest. People sign in with a password or a passkey. Whoever has an authenticator app needs a passkey, and nobody comes in by single sign-on.

**If the file goes while subflux runs, do not stop subflux.** Only subflux still has the key then, and a stop loses it. Put the file back from your copy, and subflux goes on as before. Until then no backup can be brought back, and none is removed by itself. If you have no copy, the key cannot be saved: restart subflux, and follow "The file is lost for good" below.

- **You have a copy, or its disk comes back:** put the file in its place. subflux starts again by itself within half a minute, and everything works as before.
- **The file belongs to another subflux,** which the condition `key_file_foreign` says: put the right one in its place in the same way.
- **An older copy of the key file lies there,** which the condition `key_file_older` says: what was stored since the day in `later_key_at` does not open. Put the later file in its place.
- **The file is there and cannot be used,** which the condition `key_file_unusable` says with its `reason`: for `damaged`, put a copy in its place. For `wrong_owner`, give the folder and all in it to the user subflux runs as, such as `sudo chown -R 1000:1000 /opt/appdata/subflux/keys`. For `no_access`, look at the permissions of both, and for `other` at the log.
- **The file is lost for good:**
  1. If another file lies there, such as an older or a damaged one, move it away.
  2. Run `docker exec subflux /subflux admin new-key`. It says how many stored values no longer open, and subflux starts again by itself.
  3. Give each source, media server and subtitle site its key again. Do the same for the TMDB token and the client secret of single sign-on if you use them.
  4. Let people with an authenticator app in with `docker exec subflux /subflux admin reset-second-factor <name>`, so that they set up a new one.

## When the databases are gone

If the folder of the databases is empty at a start, and the key file or a backup says that subflux ran here before, subflux makes empty databases and starts with its first setup. The condition `store_lost` says so, also after the next start, and the health check is red. Until you have chosen how to go on no backup is made, not even of what you set up anew, so choose before you set up the rest.

1. Look first whether the right folder or disk is mounted at `/data`. If not, stop subflux, mount it and start again.
2. Create the first account, as at [the first start](setup.md). Traefik's Docker provider sends nobody to a container whose health check is red, so open subflux by its own port for this.
3. [Bring a backup back](#bring-one-back). Your own backups ask for `other_store` here, because the new databases do not know them. To go on with nothing instead, [say that the settings are right](#say-that-the-settings-are-right). Within a minute the condition ends, and backups are made again. The old ones stay until you delete them.

A new subflux says the same at its first start when it finds the backups of another one in a folder below `/backups`, or a copy `subflux-*.db` of a version before 0.9. So it does when a folder there gives an error, such as a network share that does not answer, since nobody can tell then whether subflux ran before. Say there that the settings are right.

subflux looks for backups in `/data/backups`, in `/backups` and in each folder mounted below it, and `left` in the log line `store.library.lost` names what it found. If all of `/data` is gone, [choose the folder](#send-them-to-another-folder) with your backups again before you bring one back. [When the key file is gone](#when-the-key-file-is-gone) says what you have to enter once more.

## When subflux stops by itself

If the disk fails in the middle of a save, nobody can know whether that save is stored. subflux then logs `the state store does not know what it has stored` and ends, and the restart reads what is on the disk. With `restart: unless-stopped` in your `compose.yaml` this needs nothing from you. If it happens again, check the disk.

## Looking at the database

`docker exec subflux /subflux admin store-status` asks the running subflux for the library database's counts and sizes. It changes nothing.

With `--verify` it also reads the whole file for damage and counts the missing subtitles of every title again. On a large library this takes a while.

It prints one JSON object, with no name, stored value or secret in it:

| Field | What it holds |
| --- | --- |
| `Tables` | each table's `Name` and its number of `Rows` |
| `FileBytes`, `FreeBytes`, `LogBytes` | the size of the file, the space in it that is free to use again, and the size of the newest saves beside it |
| `Verified` | whether `--verify` ran |
| `Damage` | with `--verify`, what SQLite found wrong in the file, nothing when it is sound |
| `Miscounted` | with `--verify`, how many titles had a wrong number of missing subtitles, which is right again now |

## Coming from version 0.9

Version 0.9 and those before it kept everything in the folder mounted at `/config`: the settings in `config.yaml`, and the rest in `subflux.bolt`, or in `subflux.db` before that. This version begins empty. It never reads, changes or deletes those files, so no settings, locks, history or accounts come over. The subtitles beside your videos stay.

1. Stop subflux with `docker compose stop subflux`. Keep a copy of your compose file, and of `.env` if you have one.
2. Look up the addresses and keys of Sonarr, Radarr and your subtitle sites in `config.yaml`, since you enter them once more. Where it says `${SUBFLUX_...}`, the value is in your compose file or in `.env`.
3. In the part of your compose file for subflux, take `image`, `ports` and `stop_grace_period` from the [quick start](../README.md#quick-start), and mount the folder that was at `/config` at `/data`. subflux is then at `https` on port 29310, and no longer at `http` on port 8374. Your media folders, `user` and your other lines stay. If your media is mounted at `/data` itself, mount it below that, such as at `/data/media`: of two lines for `/data`, Docker Compose uses only the last one.
4. Start it with `docker compose up -d`, and follow [Set up subflux with commands](setup.md). If the status then shows `store_lost`, subflux has found old copies, so [say that the settings are right](#say-that-the-settings-are-right). Behind a reverse proxy, change that [as its page says](https.md#running-behind-a-reverse-proxy).

To go back, run `docker compose stop subflux`. Put the copy of your compose file back, with your old version in `image`, such as `ghcr.io/cplieger/subflux:v0.9.4`, and run `docker compose up -d`. The old version goes on where it was. Subtitles that this version has saved or timed meanwhile stay as they are. A browser that has opened this version by a host name goes on asking for HTTPS there, so open the old one by its IP address.

Once you need no way back, delete the old files. `config.yaml` has your keys as plain text, and each database has your accounts. If `backup.path` was another folder, the copies named `subflux-*.bolt` are there. A version before 0.9 named its copies `subflux-<time>.db`, as this version does, so look at the date of such a file before you delete it.

```bash
cd /opt/appdata/subflux && sudo rm -f config.yaml subflux.bolt* subflux-*.bolt subflux.db*
```
