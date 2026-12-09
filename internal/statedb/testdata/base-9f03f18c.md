# base-9f03f18c.bolt

A store written by subflux at commit 9f03f18c (access v1.0.0-dev.21), read by `TestBaseFileResetsAuth`. Its user, session and security-log rows use the codec versions before access v1.0.0-dev.24 (user and session 2, log 2), so the next open resets `auth`; its `core` predates the roots codec 3, so `core` resets too.

Rows: `core` holds the item `tmdb-603` (Radarr item `1` under movie root `1`). `auth` holds the owner `owner` with a passkey (`owner-cred`), an API key (`owner-key`), the auth secrets, two sessions on the owner (`plain`, a password session with `secure` false, and `sso`, an `oidc` session), and one session-class log event with `plain` true. No value is a real credential.

Made by a throwaway test in a checkout of 9f03f18c, which opens a store with `productionConfig`, writes the rows above through `Store` and `AccountStore`, and reopens it with a compaction policy that always compacts, so the file is 64 KiB.
