# Database maintenance

This page covers what happens to the subflux database, `/config/subflux.bolt`, when its format changes, when the file is damaged and when it grows, for readers whose container stops at boot or whose database has grown large. The commands use `/opt/appdata/subflux`, the host folder the example `compose.yaml` mounts at `/config`. Use your own folder if it differs.

## When the format changes

A release that changes how subflux stores its data cannot convert what an older release stored. The database has two parts, the accounts and everything else, and the first start of such a release looks at what each changed part holds:

- With a user account in the accounts, or a manual lock, a download or a subtitle subflux manages in the rest, subflux [refuses to start](#when-subflux-refuses-to-erase-your-data) and changes nothing.
- With none of those, subflux resets the changed parts, and the next scan refills the library from your sources and the files on disk.

To reset, subflux:

1. keeps the whole old file beside the new one as `subflux.bolt.<8 hex digits>.<UTC time>.old`, such as `subflux.bolt.0a1b2c3d.20261103T120000.000000000Z.old`,
2. deletes all but the two newest `.old` copies,
3. recreates the parts of the database whose format changed, empty,
4. logs one `the state store's format changed; its changed parts were reset` warning naming each recreated part and the kept copy, once the database has opened.

A reset of the part beside the accounts loses the job history, the waits after a search found nothing, queued work, unfinished subtitle writes and which provider credentials were disabled.

Settings live in `config.yaml`, outside the database, so no reset touches them. An upgrade from 0.9 is the exception to the refusal: its first start resets the whole file, so its users, passkeys, API keys, manual locks and download history are not carried over.

The copy is complete before anything is recreated, so it is the way back whatever happens after it. The `.old` copies are only for you: subflux never reads them, so delete them once you no longer need them.

### When subflux refuses to erase your data

The start stops with this error in `docker logs subflux`:

```text
could not open the state store: it holds accounts, locks, download history or managed subtitles this version cannot convert and will not erase; nothing was changed, so run the previous version again, or see docs/database-maintenance.md
```

The database is as it was, so the release you ran before still opens it with everything in it. Set `image:` in your `compose.yaml` back to that release and run `docker compose up -d subflux`.

To run the new release without the old data instead, start over with an empty database. That loses the accounts with their passkeys, second factors and API keys, the manual locks, the download history, the timing offsets and which subtitles subflux manages. Subtitle files stay on disk, and subflux lists them as not managed.

1. Stop the container with `docker compose stop subflux`.
2. Move the database aside with `mv /opt/appdata/subflux/subflux.bolt /opt/appdata/subflux/subflux.bolt.$(date +%F)`, and keep a copy of `config.yaml` beside it.
3. Fix what the new release refuses in `config.yaml`, as its release notes list.
4. Start the new release. It creates an empty database, and the next scan refills the library.
5. Create the owner with `docker exec subflux /subflux create-user <name> --role admin`, which prints the owner's temporary password. If password sign-in is off in the settings subflux runs with, such as with `auth.password_login: false` in `config.yaml`, run `docker exec subflux /subflux enable-password-login` first.
6. Recreate the other users with `create-user`. Have each user sign in with their temporary password and set their own credential; a password that expired unspent is replaced with `temporary-password <name>`.
7. Only then mint new API keys with `create-key` and replace the old ones in every client: `temporary-password` revokes the user's keys.

To go back, stop subflux, put the two kept files back and start the old release.

## When the database cannot be opened

Every failure to open the database stops the boot, with a `could not open the state store` error in `docker logs subflux`. What the start changed before the failure stays, such as a format reset, whose `.old` copy is the way back.

- `the state store is held by another process`: another program holds the database's lock file, `subflux.bolt.lock`, such as a second subflux container on the same folder. subflux waits 5 seconds for it, then stops. Stop the other program and start the container again.
- `the store file is not a valid database`: the file is damaged or is not a database. Recover it as below.

To recover a damaged file:

1. Stop the container with `docker compose stop subflux`.
2. Move the damaged file aside with `mv /opt/appdata/subflux/subflux.bolt /opt/appdata/subflux/subflux.bolt.corrupt`.
3. If you have a copy of the file from before the damage, copy it to `/opt/appdata/subflux/subflux.bolt`. Otherwise skip this step: with no file, the start creates an empty database when it opens the store.
4. Start the container. An empty database is refilled by the next scan, and loses the same things [starting over](#when-subflux-refuses-to-erase-your-data) does.

## Compaction

The database reuses its free space but does not shrink its file on its own while running. At each start, subflux tries to compact the file when its free pages make up at least half of it and at least 64 MiB. A compaction that finds the file is not a valid database stops the start, as [When the database cannot be opened](#when-the-database-cannot-be-opened) describes. After any other failed compaction subflux goes on to open the uncompacted file, and when the compacted file is in place but its folder cannot be flushed to disk, it goes on to open the compacted file. Once the database has opened, subflux logs `the state store was compacted`, or one of the warnings `the state store could not be compacted` and `the state store was compacted, but its folder could not be flushed to disk`. You never need to compact it by hand.

## Inspecting the database

`subflux store` asks the running subflux for the database's counts and sizes, through the admin socket inside the container. Run it with `docker exec subflux /subflux store`. It needs the container running, since only the running process can open the file.

- `subflux store` reads the counts and sizes and changes nothing.
- `subflux store --verify` also rebuilds every index, counter and derived row (each item's subtitle coverage and the library counts) from the rows they come from, and lists each one that differs. It changes nothing, and on a large library it takes a while. It needs settings the running subflux has activated: until then, such as with no `config.yaml` or one that does not load, it fails with `no activation is in force yet`.
- `subflux store --verify --repair` rewrites each index entry, counter and derived row that `--verify` found different. It never rewrites a primary row: a media item, a download, a lock or an account stays as stored. `--repair` without `--verify` is refused.

It prints one JSON object, holding no key, stored value or secret:

| Field | What it holds |
| --- | --- |
| `Namespaces` | each part of the database: its `Name`, its `Format` digest and its `Tables`, each with a `Name`, its row count `Rows` and the `Bytes` its pages use |
| `Mismatches` | with `--verify`, each table, index, counter or derived row that differs: its `Name`, the `Missing`, `Extra` and `Undecodable` entries, and `Repaired` when `--repair` rewrote it |
| `Verified` | whether `--verify` ran |
| `Rev`, `OldestRetained`, `ConfigRev` | the newest change revision, the oldest one still kept for live updates, and the revision of the settings in force |
| `Commits` | the write transactions committed since subflux started |
| `FileBytes`, `FreeBytes` | the file's size and its free space, which compaction returns |
| `Epoch` | a random identity for this run's open of the file, new at every start |

A row that cannot be decoded during `--verify` stops the command with a `could not verify the state store` error naming its table; recover the file as in [When the database cannot be opened](#when-the-database-cannot-be-opened).

## Removing unused database files

subflux keeps its data in `/config/subflux.bolt`, the lock file `subflux.bolt.lock` beside it, and the `.old` copies a reset keeps. It never reads, prunes or deletes files named `subflux.db`, `subflux.db-wal`, `subflux.db-shm` or `subflux-<timestamp>.db`. If your settings folder holds any of them, they are unused and only take up space.

To remove them:

1. Stop the container with `docker compose stop subflux`.
2. Delete them with `sudo rm -f /opt/appdata/subflux/subflux.db /opt/appdata/subflux/subflux.db-wal /opt/appdata/subflux/subflux.db-shm /opt/appdata/subflux/subflux-*.db`.
3. Start the container.

## Checking the host kernel

ext4 with the `fast_commit` feature had a bug that could damage memory-mapped files on an unclean shutdown. subflux maps its database file into memory for reads, so the file is exposed to it. The fix is in Linux 5.10.94 and later on the 5.10 branch, and 5.15.17 and later on the 5.15 branch.

Run `uname -r` on the host and compare the version with those two.

| Platform | Kernel | Status |
| --- | --- | --- |
| TrueNAS Community (ZFS) | 6.x | Not affected, ZFS is not ext4 |
| DietPi or Raspberry Pi | 6.x | Not affected, above the fixed versions |
| Synology DSM | 4.4.x | Not affected |

ZFS hosts are not affected, because ZFS uses its own copy-on-write transactions. TrueNAS and other ZFS-backed Docker hosts need no action.

On an affected ext4 host, do one of these:

- Unmount the filesystem and turn `fast_commit` off with `tune2fs -O ^fast_commit /dev/sdXn`.
- Upgrade the kernel to a fixed version.
