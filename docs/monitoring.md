# Monitoring and alerts

This page lists what subflux reports about itself and the alert rules that ship with it, for readers who run Prometheus or a similar ruler.

## What you get

subflux serves Prometheus metrics at `/metrics` on port 8375, its ops port, with no login, such as a scrape of `subflux:8375`. `OPS_LISTEN_ADDR` moves the port. The ops port serves only `/metrics`, `/healthz` and `/readyz`. It answers the host names in `server.allowed_hosts` and a request from inside the container to `localhost` or a loopback address, so add the name your scraper uses, such as `subflux`, to `server.allowed_hosts`; with that list empty, a scrape from another container is refused with 403 `host_not_allowed`. Edit `config.yaml` and restart subflux to apply a change to the list; a name listed there is also answered on ports 8373 and 8374, which keep answering IP addresses and `localhost`. To keep the port private, set `OPS_LISTEN_ADDR` to `127.0.0.1:8375` or do not publish it.

The `dev` branch is being rebuilt, so its image exports only the series below. The series for media roots and the database return with the parts of subflux that own them.

| Metric | Owner | Meaning |
| --- | --- | --- |
| `subflux_http_requests_total{method,path,status}` | web server | requests the web page and API answered on ports 8373 and 8374, labelled with the matched route; scrapes and health probes on port 8375 are not counted |
| `subflux_http_request_duration_seconds` | web server | how long each request took, in buckets up to 30 seconds |
| `subflux_panics_total` | web server | request handlers that crashed and were answered with a 500 |
| `subflux_config_mode{mode}` | settings | 1 for the current state of `config.yaml` (`unconfigured`, `failed` or `active`), 0 for the others |
| `subflux_condition{code,id}` | status | one series for each condition code and each subject it can be about, 1 while that condition is active and 0 otherwise; a code with no subject has no `id` label, and a removed subject's series goes away |
| `subflux_build_info{version}` | build | always 1, labelled with the running version |
| `subflux_tls_root_expiry_seconds` | web server | the seconds until the local TLS root in `/config/tls` expires, negative once it has; the root is created valid for ten years |
| `subflux_auth_events_dropped_total` | accounts | sign-in audit lines (failed sign-ins, refusals and rate limits) dropped because their log queue was full; a rising count means a burst of refused requests outran the log |
| `subflux_scan_last_complete_timestamp_seconds{source}` | scan | when the media source's latest full scan completed, or when its scan loop started before one has; a removed source's series goes away |
| `subflux_source_reachable{id}` | scan | 1 when the media source's latest scan check reached its API, 0 when it got no answer, was refused, or got a 404 or a page that is not its API; absent until its first check ends, and a removed source's series goes away |
| `subflux_scan_whole_interval_seconds` | scan | the `scan.whole_interval` setting in force |
| `subflux_subtitles_saved_total` | media writer | downloaded subtitles saved beside a video since subflux started |
| `subflux_provider_calls_total{provider,op,result}` | search | searches and downloads asked of each subtitle site, by how they ended |
| `subflux_provider_call_duration_seconds{provider,op}` | search | how long each of those calls took |
| `subflux_provider_health{provider,health}` | search | 1 for the site's current health (`ok`, `degraded` or `disabled`), 0 for the others |
| `subflux_sync_runs_total{origin,method,verdict}` | timing | timing checks, by what asked for them, what they compared against and their result |
| `subflux_sync_failures_total{stage}` | timing | timing checks that failed, by the step that failed |
| `subflux_sync_slot_wait_seconds` | timing | how long each timing check waited for its turn |
| `subflux_sync_run_seconds{method}` | timing | how long each timing check ran |
| `subflux_sync_queue_depth{class}` | timing | timing checks waiting for their turn |
| `subflux_backup_enabled` | backup | 1 while `backup.enabled` is on, else 0 |
| `subflux_backup_interval_seconds` | backup | the `backup.frequency` setting in force |
| `subflux_backup_last_success_timestamp_seconds` | backup | when the newest backup in `backup.path` was made, read from its file name; 0 before any |
| `subflux_backup_failures_total` | backup | scheduled backup runs that failed |

The `go_*` and `process_*` series, such as `process_start_time_seconds`, describe the subflux process itself.

The `id` label of `subflux_condition` names what a condition is about: a subtitle site, media source or media server by the name you gave it, or a media root by a short id, eight hex digits derived from its path. `subflux_source_reachable` carries the media source's name in its `id` label too. Anyone who can reach `/metrics` can read those names and ids.

## Logs

subflux writes structured logs to the container log, with UTC timestamps. `server.log_format` picks JSON, the default, or text, and takes effect at the next restart; until then subflux reports a `restart_pending` condition. The logger picks up the latest saved `server.log_level` without a restart.

## Knowing the app is alive

The container's healthcheck runs `subflux health`, which asks `GET /healthz` on the ops port over loopback, at `OPS_LISTEN_ADDR`'s port, so Docker marks the container unhealthy when subflux stops answering or reports itself unhealthy. Docker's health state notifies nobody. To be told when subflux is down, load the alert rules below, whose `SubfluxTargetDown` and `SubfluxTargetAbsent` fire when Prometheus cannot scrape it, or point an uptime prober at `GET /healthz` on the ops port. That endpoint answers without a login: `200` with `{"status":"ok"}` while subflux runs with its settings loaded, and `503` listing a fixed reason for each failing check otherwise: "subflux is starting or shutting down", or "The settings file did not load." `GET /readyz` on the same port, also without a login, answers `200` once the state store is open and ports 8373 and 8374 serve, and `503` with the reason "subflux is starting or shutting down" before that and from the moment a shutdown begins. A settings file that does not load does not change it: readiness checks only that subflux serves.

## Alerting

Load the rules in [`alerts/promql.yaml`](../alerts/promql.yaml) into Prometheus or the Mimir ruler, as [Loading metric alert rules](https://github.com/cplieger/docs/blob/main/docs/monitoring.md#loading-metric-alert-rules) shows. They cover:

| Alert | Fires when | Severity |
| --- | --- | --- |
| `SubfluxTargetDown` | no successful scrape for 15m, so every other rule here is blind | warning |
| `SubfluxTargetAbsent` | there is no `up` series at all, so subflux is no longer a configured target | warning |
| `SubfluxHTTP5xx` | more than 5 server errors in 10m | warning |
| `SubfluxProviderUnusable` | a subtitle site's problem has stood for 65m, longer than one cooldown and the retry after it | warning |
| `SubfluxMediaUnavailable` | a media root could not be read for 5m | warning |
| `SubfluxSourceUnreachable` | a media source could not be reached, refused subflux's credentials or did not answer as its API for 15m | warning |
| `SubfluxScanStalled` | a media source has gone two full scan intervals with no completed full scan, for 2h | warning |
| `SubfluxStoreWriteFailing` | writes to the database have failed for 5m | critical |
| `SubfluxBackupStale` | backups are on and none has succeeded for two backup intervals, on an instance that has run for an hour, for 15m | warning |
| `SubfluxConfigNotLive` | `config.yaml` may not have matched the live settings for 15m, after a failed restore | warning |
| `SubfluxAdminSocketFailed` | the admin socket could not be opened at start, for 15m | warning |
| `SubfluxJobRecordsUnsaved` | finished jobs have waited 15m to be stored, while the database itself is writable | warning |
| `SubfluxSubtitleWritesWaiting` | subtitle writes have waited 15m for their media folders, while no media root is unreadable | warning |
| `SubfluxProviderDataStale` | data a subtitle site needs has failed to refresh for 15m | warning |
| `SubfluxSourceDegraded` | a media source subflux reaches has reported a problem for 15m | warning |
| `SubfluxSourceOverlapping` | a media source has reported videos another source owns for 15m | warning |
| `SubfluxMediaServerUnusable` | a media server could not be set up, reached or used for 15m | warning |
| `SubfluxTrustedProxyRefused` | a `server.trusted_proxies` entry has been refused for 15m, so no proxy is trusted | warning |
| `SubfluxTrustedProxiesUnverifiable` | the host's default gateway addresses could not be read or watched for 15m, so no proxy is trusted | warning |
| `SubfluxTLSRootExpiring` | the local TLS root has been inside its last 90 days for 15m | warning |
| `SubfluxTLSReissueFailing` | re-issuing the HTTPS certificate has failed for 15m, longer than one retry | warning |

`SubfluxTargetDown` and `SubfluxTargetAbsent` are two rules because neither covers the other. `up == 0` catches a configured target that is failing and keeps its labels. `absent(up{job="subflux"})` catches a target that no longer exists, such as a dropped scrape target, a removed scrape config, or a deleted Kubernetes pod or ServiceMonitor. Keep the job matcher exact. A regex `absent()` asks whether any matching target is up, so one healthy replica hides every failed one, and its result carries no `job` label to route on.

The two target rules pin `job="subflux"`, because they read the synthetic `up` series and a bare `up == 0` would fire on every unrelated target in your Prometheus. Set that matcher to whatever your scrape config calls subflux. The rules that read subflux's own metrics carry no job matcher, so add one if you run more than one instance.

### Condition codes

Each condition subflux reports is one `subflux_condition` series for each subject it can be about. Its `code` decides which rule pages for it:

| Code | What it means | Rule |
| --- | --- | --- |
| `config` | `config.yaml` may not match the live settings after a failed restore, as [Recovering settings](configuration.md#recovering-settings) explains | `SubfluxConfigNotLive` |
| `restart_pending` | a saved log format waits for a restart, or `config.yaml` sets `auth.disable_auth: true` while login is on | none |
| `job_records` | finished jobs are not yet stored | `SubfluxJobRecordsUnsaved`, unless `store` is active on the same instance |
| `store` | a write to the database failed | `SubfluxStoreWriteFailing` |
| `backup` | a scheduled backup failed | none; `SubfluxBackupStale` pages when no backup succeeds for two backup intervals |
| `auth_disabled` | login is turned off by `auth.disable_auth` | none |
| `admin_socket` | the admin socket could not be opened | `SubfluxAdminSocketFailed` |
| `pending_writes` | subtitle changes wait to be written | `SubfluxSubtitleWritesWaiting`, unless `media_root` is active on the same instance |
| `provider` | a subtitle site rejected its credentials or cannot be reached | `SubfluxProviderUnusable` |
| `provider_data` | data a subtitle site needs, such as AnimeTosho's anime map, could not be refreshed | `SubfluxProviderDataStale` |
| `source` | a media source cannot be reached or needs attention. When a catalogue refused its token in subflux's settings or cannot place a root's episode order, the condition's `catalogue` fact names it, `tvdb` or `tmdb`, so you know which token to fix, and its `series` fact names the series as the source titles it | `SubfluxSourceUnreachable` while `subflux_source_reachable` is 0, else `SubfluxSourceDegraded` |
| `source_overlap` | a media source reports videos or episodes another source already owns | `SubfluxSourceOverlapping` |
| `media_server` | a media server cannot be reached or refuses subflux | `SubfluxMediaServerUnusable` |
| `media_root` | a media root cannot be read | `SubfluxMediaUnavailable` |
| `trusted_proxies_refused` | a `server.trusted_proxies` entry is not one IP address, is a range or is the host's default gateway, so no proxy is trusted. Its `id` is the entry's position in the list, from 0 | `SubfluxTrustedProxyRefused` |
| `trusted_proxies_unverifiable` | the host's default gateway addresses cannot be read or watched while `server.trusted_proxies` lists a proxy, so no proxy is trusted | `SubfluxTrustedProxiesUnverifiable` |
| `tls_root_expiring` | the local TLS root expires within 90 days. Its `not_after_at` fact is when, and its `root_fingerprint` fact is the root's SHA-256 fingerprint. Rotate it in the five steps of [Rotating the root](hardening.md#rotating-the-root) | `SubfluxTLSRootExpiring` |
| `tls_reissue_failed` | re-issuing the HTTPS certificate failed, and the previous one is still served | `SubfluxTLSReissueFailing` |
| `tls_leaf_file_unwritten` | a write of the HTTPS certificate to `/config/tls/leaf.pem` failed, as [The local root and the serving certificate](hardening.md#the-local-root-and-the-serving-certificate) explains | none |
| `tls_candidate_root_invalid` | the staged candidate root, `/config/tls/root.candidate.pem`, does not load; see [Rotating the root](hardening.md#rotating-the-root) | none |
| `host_list_refused` | a host in `server.allowed_hosts`, or one the passkey or single sign-on settings name, cannot be named in the HTTPS certificate, so it is left out. Its `id` is `alias.` and the host's position, from 0, in that list: the allowed hosts in order, each once, then the others | none |
| `host_list_empty` | never raised: an empty `server.allowed_hosts` is a supported setup, reached by IP address | none |
| `host_setting_refused` | never raised: each `server.allowed_hosts` entry is checked when `config.yaml` loads | none |

`restart_pending` and `auth_disabled` page nobody, since one is a restart request and the other a setting you chose. `tls_leaf_file_unwritten`, `tls_candidate_root_invalid` and `host_list_refused` page nobody either, since the certificate in use still serves and the status header shows each one. `backup` pages nobody either, since `SubfluxBackupStale` reads the backup series instead: one failed run that the next retry repairs pages nobody, and an instance that never made a backup pages once it has run an hour. `job_records` and `pending_writes` usually follow from a database or media root fault, so each stays quiet while its cause is active on the same subflux instance, and that cause pages once. Today's build sets up no media server, so no `media_server` series appears until media server support ships.
