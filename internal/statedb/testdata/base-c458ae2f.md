# base-c458ae2f.bolt

A store written by subflux at commit c458ae2f, read by `TestPreviousFormatResetsCore`. Its `core` rows use the codec versions before the stored scheme, the reasons and the holds (roots 3, sightings 2, items 1, instances 1, root evidence 2, the item reference key 1), so the next open resets `core`; its `auth` predates the session codec 4, so `auth` resets too.

Rows: `core` holds Sonarr series root `81189` (TVDB 81189) with episode `1` at `/tv/Show/S01E01.mkv` keyed `tvdb-81189-s01e01`, its instance, a lock on it and the source's scope row. `auth` holds the admin `owner` and the auth secrets. No value is a real credential or path.

Made by a throwaway test in a checkout of c458ae2f, which opens a store with `productionConfig`, writes the rows above through `Store` and `AccountStore` and closes it; the file was then compacted with `go.etcd.io/bbolt` v1.5.0's `Compact` by a program outside this repository, so it is 64 KiB.
