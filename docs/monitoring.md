# Monitoring and alerts

This page lists what subflux reports about itself and the alert rules that ship with it, for readers who run Prometheus or a similar ruler.

## What you get

subflux serves Prometheus metrics at `/metrics` on port 29311, its ops port, with no login, such as a scrape of `subflux:29311`. `OPS_LISTEN_ADDR` moves the port. The ops port serves only `/metrics`, `/healthz` and `/readyz`. It answers every IP address, `localhost` and the names you saved for subflux. When your scraper uses a name, such as `subflux`, save it among them, else the scrape is refused with 403 `host_not_allowed`. The change takes effect at once, and the name is then also answered on ports 29312 and 29310. To keep the port private, set `OPS_LISTEN_ADDR` to `127.0.0.1:29311` or do not publish it.

These are the series of subflux itself.

| Metric | Owner | Meaning |
| --- | --- | --- |
| `subflux_http_requests_total{method,route,code,refusal}` | web server | requests answered on ports 29310 and 29312, by the matched route and the status code. `refusal` is the reason when one was refused before it reached a route, such as `host_not_allowed`; scrapes and health probes on port 29311 are not counted |
| `subflux_http_request_duration_seconds` | web server | how long each request took, in buckets up to 30 seconds |
| `subflux_panics_total` | web server | request handlers that crashed and were answered with a 500 |
| `subflux_condition{code,id}` | status | one series for each condition code and each subject it can be about, 1 while that condition is active and 0 otherwise; a code with no subject has no `id` label, and a removed subject's series goes away |
| `subflux_errors_logged_total{event}` | log | lines that subflux logged at ERROR since it started, by their name |
| `subflux_build_info{version}` | build | always 1, labelled with the running version |
| `subflux_tls_root_expiry_seconds` | web server | the seconds until the local TLS root in `/data/tls` expires, negative once it has; the root is created valid for ten years |
| `subflux_scans_total{source}` | scan | full scans of the media source that completed since subflux started |
| `subflux_scan_last_success_timestamp_seconds{source}` | scan | when the media source's latest full scan completed, also before a restart, and 0 before one has; a removed source's series goes away |
| `subflux_scan_deadline_timestamp_seconds{source}` | scan | by when the media source's next full scan has to have completed: two intervals after the last one, or after subflux began to read the source. Neither a scan that fails nor a restart moves it |
| `subflux_source_reachable{source}` | scan | 1 when the media source's latest scan check reached its API, 0 when it got no answer, was refused, or got a 404 or a page that is not its API; absent until its first check ends, and a removed source's series goes away |
| `subflux_backup_enabled` | backup | 1 while the nightly backups are on in the settings, also before anybody has set subflux up, else 0 |
| `subflux_backup_last_success_timestamp_seconds{file}` | backup | when the newest good backup of each database was made; 0 before any |
| `subflux_backup_failures_total{file}` | backup | backups that failed since subflux started, those you asked for too |
| `subflux_backup_deadline_timestamp_seconds` | backup | by when the next nightly backup has to have ended; 0 while there are none |
| `subflux_store_file_bytes{file}` | database | the size of each database with its log. `file` is `subflux` or `accounts` |
| `subflux_store_unused_bytes{file}` | database | the room of deleted rows in it, which new rows use again |
| `subflux_store_log_bytes{file}` | database | the size of its log |
| `subflux_store_disk_free_bytes` | database | the room left on the disk of the databases |
| `subflux_store_saves_total{file,result}` | database | saves since subflux started: `saved`, `failed` when the disk refused one, or `refused` when subflux did |
| `subflux_site_calls_total{site,op,result}` | subtitle sites | calls to each subtitle site: a `search`, a `fetch` of a subtitle or a `test`, by how it ended, such as `ok`, `auth` for refused credentials or `rate_limited` |
| `subflux_site_call_duration_seconds{site,op}` | subtitle sites | how long such a call took |
| `subflux_site_health{site,health}` | subtitle sites | 1 for the state a site is in, `ok`, `degraded` while it rests, or `disabled` after it has refused its credentials three times, and 0 for the others |
| `subflux_subtitle_saves_total{site,by,result}` | search | subtitles from each site that were `saved` beside a video, or `failed` to be, by a `search` or by a `person` |
| `subflux_sync_runs_total{origin,method,verdict}` | timing | timing checks, by what asked for them, what the subtitle was compared with, and what came out |
| `subflux_sync_failures_total{stage}` | timing | timing checks that broke off, by where |
| `subflux_sync_run_seconds{method}` | timing | how long a timing check took |
| `subflux_sync_slot_wait_seconds` | timing | how long a timing check waited for its turn |
| `subflux_sync_queue_depth{class}` | timing | timing checks that wait for their turn |

The `go_*` and `process_*` series, such as `process_start_time_seconds`, describe the subflux process itself.

The `id` label of `subflux_condition` names what a condition is about: a subtitle site, media source or media server by the name you gave it, or a media root by a short id, eight hex digits derived from its path. Other series carry the name of a media source in `source` and that of a subtitle site in `site`. Anyone who can reach `/metrics` can read those names and ids.

## Logs

subflux writes structured logs to the container log, with UTC timestamps. The message of each line is a fixed name of three words, such as `search.subtitle.delivered` or `backup.run.failed`, so a filter or an alert of yours can rely on it. What a person should know beside the name stands in `detail`, what went wrong in `error`, and the ids in fields such as `source_id`, `instance_id` and `job_id`. A sign-in or a change of an account is a line that begins with `auth.`, such as `auth.sign_in.refused`, with `username`, `user_id` and `client_ip`. A name that nobody has is left out, since it can be a password in the wrong field.

When your container has a memory limit, subflux keeps to it. The line `memlimit.limit.near` says that it needs more memory than that. It comes at most once for each start.

Everything in the table of [condition codes](#condition-codes) is in the log too: `condition.state.began` when it begins, at ERROR for a problem and WARN for a warning, `condition.state.changed`, and `condition.state.ended`. Each line has the `code`, the `id` and what it means in `detail`. While a database does not open, the log says so as `store.file.open_failed` instead.

The log is JSON, or text if you save that in the [`log` section](configuration.md). A saved format and a saved level count at once.

### With Loki

If Loki collects the logs of your containers, give the lines of subflux the label `service_name` with the value `subflux`. With Grafana Alloy, this rule in `discovery.relabel` does that, and leaves every other container as it is:

```alloy
rule {
  source_labels = ["__meta_docker_container_label_org_opencontainers_image_title"]
  regex         = "(subflux)"
  target_label  = "service_name"
}
```

### The lines of subflux

The shared libraries write further lines, such as `auth.sign_in.refused`, `condition.state.began`, `lifecycle.part.ended` and `backup.remove_failed`.

| Area | What it is about | Lines |
| --- | --- | --- |
| admin | commands typed on the server | `admin.command.done`, `admin.command.failed`, `admin.command.refused`, `admin.peer.refused`, `admin.socket.unavailable` |
| anime_map | the anime list of AnimeTosho's numbers | `anime_map.file.indexed`, `anime_map.refresh.failed`, `anime_map.refresh.panicked` |
| app | the start and the end of subflux | `app.outage.unclosed`, `app.run.failed`, `app.server.started`, `app.start.failed`, `app.stop.failed` |
| auth | the sign-in, beside the lines of its library | `auth.conditions.unread`, `auth.passkeys.off`, `auth.provider.unavailable` |
| backup | backups | `backup.check.failed`, `backup.job.unrecorded`, `backup.keep_all.not_noted`, `backup.run.cancelled`, `backup.run.completed`, `backup.run.failed`, `backup.run.started` |
| cache | answers kept for a while | `cache.fetch.panicked` |
| condition | a condition that could not be told as it should | `condition.facts.unfit`, `condition.subject.unknown` |
| connection | addresses and keys of other services | `connection.key.kept_back`, `connection.key.moved`, `connection.test.started` |
| http | the web server | `http.client.public` |
| job | jobs and their records | `job.answer.failed`, `job.kind.invalid`, `job.outcome.invalid`, `job.record.failed`, `job.record.unwritten`, `job.records.full`, `job.state.invalid`, `job.sweep.failed`, `job.sweep.finished`, `job.sweep.started` |
| library | what somebody changes in the library | `library.languages.changed`, `library.lock.changed` |
| live | open pages that hear of changes | `live.lists.timed_out` |
| media_root | folders with videos | `media_root.folder.unavailable` |
| media_server | Plex and Jellyfin | `media_server.adapter.panicked`, `media_server.close.timed_out`, `media_server.folders.refused` |
| order | the order of episodes | `order.episodes.unplaced`, `order.series.mismatched`, `order.series.unknown`, `order.series.unread`, `order.titles.unanswered` |
| outbound | the proxy for requests to the outside | `outbound.proxy.set` |
| preview | the video preview | `preview.piece.failed` |
| proxy | reverse proxies in front of subflux | `proxy.peer.untrusted`, `proxy.trusted.unapplied` |
| refresh | telling media servers about new subtitles | `refresh.rescan.failed`, `refresh.rescan.given_up`, `refresh.rescan.unsure`, `refresh.targets.unread`, `refresh.video.failed`, `refresh.video.given_up`, `refresh.video.unnoted`, `refresh.videos.missing`, `refresh.videos.unread` |
| scan | reading the media sources | `scan.batch.failed`, `scan.batch.unrecorded`, `scan.cursor.expired`, `scan.cursor.partial`, `scan.cursor.undeleted`, `scan.cursor.unread`, `scan.pass.cancelled`, `scan.pass.completed`, `scan.pass.failed`, `scan.pass.interrupted`, `scan.pass.started`, `scan.pass.unclosed`, `scan.pass.unrecorded`, `scan.schedule.refused` |
| search | searches and what they save | `search.attempt.refused`, `search.attempt.unrecorded`, `search.candidate.unkept`, `search.delivery.refused`, `search.download.failed`, `search.download.unfinished`, `search.fetch.failed`, `search.probe.failed`, `search.queue.paused`, `search.queue.recovered`, `search.queue.resumed`, `search.queue.unread`, `search.refit.done`, `search.refit.failed`, `search.round.dropped`, `search.run.deferred`, `search.run.failed`, `search.run.given_up`, `search.run.unqueued`, `search.subtitle.delivered`, `search.upload.refused`, `search.upload.unread`, `search.video.unhashed`, `search.video.unopened`, `search.work.corrupt`, `search.work.unacknowledged` |
| settings | settings | `settings.apply.failed`, `settings.section.refused`, `settings.value.refused` |
| site | subtitle sites | `site.adapter.panicked`, `site.answer.cut`, `site.close.timed_out`, `site.download.panicked`, `site.download.uncached`, `site.entry.panicked`, `site.episode.unmatched`, `site.list.panicked`, `site.quota.low`, `site.record.undeleted`, `site.record.unread`, `site.record.unwritten`, `site.rest.ended`, `site.search.cut`, `site.state.changed` |
| source | Sonarr and Radarr | `source.adapter.panicked`, `source.answer.cut`, `source.conditions.unread`, `source.folders.dropped`, `source.folders.refused`, `source.folders.unread`, `source.history.ahead`, `source.instance.changed`, `source.movies.unidentified`, `source.scope.unconfirmed`, `source.series.unlisted`, `source.stream.failed`, `source.tags.unmatched`, `source.version.changed` |
| store | the databases and the key file | `store.file.changed`, `store.file.open_failed`, `store.folder.unmounted`, `store.key.foreign`, `store.key.missing`, `store.key.older`, `store.key.unchecked`, `store.key.unusable`, `store.library.lost`, `store.loss.settled`, `store.loss.unsettled`, `store.state.unread`, `store.write.failed` |
| subtitle | subtitle files that somebody changes | `subtitle.file.chosen`, `subtitle.file.corrected`, `subtitle.file.deleted`, `subtitle.file.gone`, `subtitle.file.renamed`, `subtitle.file.timed`, `subtitle.file.undeleted`, `subtitle.file.unread` |
| sync | timing | `sync.job.ended`, `sync.job.resumed`, `sync.job.unrecorded`, `sync.job.waiting`, `sync.subtitle.failed`, `sync.subtitle.other_cut`, `sync.subtitle.panicked` |
| tls | certificates | `tls.certificate.unopened`, `tls.certificate.unwritten` |
| write | files beside a video | `write.file.refused`, `write.file.unlanded`, `write.folder.gone`, `write.folder.recovered`, `write.folder.refused`, `write.folder.unqueued`, `write.pending.uncounted`, `write.pending.unread`, `write.probe.unswept`, `write.publish.chosen`, `write.recovery.done`, `write.recovery.failed`, `write.recovery.pending`, `write.replaced.kept`, `write.replaced.unread`, `write.root.gone`, `write.stage.removed`, `write.video.outside` |

## Knowing the app is alive

The container's healthcheck runs `subflux health`, which asks `GET /healthz` on the ops port over loopback, at `OPS_LISTEN_ADDR`'s port, so Docker marks the container unhealthy when subflux stops answering or reports itself unhealthy. Docker's health state notifies nobody. To be told when subflux is down, load the alert rules below, whose `SubfluxDown` fires when Prometheus cannot scrape it, or point an uptime prober at `GET /healthz` on the ops port. That endpoint answers without a login: `200` with `{"status":"ok"}` while subflux runs, and otherwise `503` with a fixed reason:

- "subflux is starting or shutting down", or "a database does not open" when people cannot sign in either.
- A [condition](#condition-codes), by its name and what it means, about a folder that you mounted for subflux. `media_root` and `media_folder`: a folder with videos is away, full or takes no subtitles. `store_gone`, `store_saves_failing` and `store_end_unknown`: a database cannot be saved, such as on a full disk. `store_lost`: the databases were gone at a start, or a folder for backups gave an error at the first one, and nobody has chosen yet how to go on. `backup_failed`, and `backup_folder_gone` once a backup could not be written there. subflux goes on meanwhile, and the answer is `200` again once the folder is back, or for `store_lost` once somebody has chosen. A folder that nobody has mounted, such as in a wrong path mapping, is a setting and changes nothing here.
- A condition about its own data: `store_unreadable` while the database of the library does not open, and `key_file_missing`, `key_file_foreign`, `key_file_unusable` or `key_file_older` while [the key file](database-maintenance.md#when-the-key-file-is-gone) is not in its place.
- A part that has stopped while the others go on: reading a media source, the search for subtitles, a backup, or putting the settings in force.

A source, a media server or a site that is away leaves it at `200`. When a part has stopped, the log has `health.loop.stalled` with the same part. A restart of the container helps, unless a share or a disk no longer answers. An open page still works until then. No alert rule covers a stopped search or stopped settings, so ask `/healthz` for those.

Traefik's Docker provider sends nobody to a container that is unhealthy. While subflux is, open it by its own port to see what is wrong.

`GET /readyz` on the same port, also without a login, answers `200` once people can sign in on ports 29312 and 29310, and `503` with the reason "subflux is starting or shutting down" before that and from the moment a shutdown begins.

## Alerting

Load the rules in [`alerts/promql.yaml`](../alerts/promql.yaml) into Prometheus or the Mimir ruler, as [Loading metric alert rules](https://github.com/cplieger/docs/blob/main/docs/monitoring.md#loading-metric-alert-rules) shows. They cover:

| Alert | Fires when | Severity |
| --- | --- | --- |
| `SubfluxDown` | no scrape has worked for 5m, or Prometheus has no such target, so every other rule here is blind | warning |
| `SubfluxHTTP5xx` | more than 5 server errors in 10m on one instance | warning |
| `SubfluxSiteUnusable` | a subtitle site's problem has stood for 65m, longer than one cooldown and the retry after it | warning |
| `SubfluxMediaUnavailable` | a media root could not be read or written for 5m | warning |
| `SubfluxMediaUnwritable` | a folder has taken no subtitle file for 5m, or its disk is full | warning |
| `SubfluxSourceUnreachable` | a media source could not be reached, refused subflux's credentials or did not answer as its API for 15m | warning |
| `SubfluxScanStalled` | a media source has gone two full scan intervals with no completed full scan, for 2h | warning |
| `SubfluxErrorLogged` | subflux logged a line at ERROR in the last 15m that no other rule here covers. Its `event` is the name of the line | warning |
| `SubfluxStoreWriteFailing` | for 3m, a database has not opened, is damaged, has gone or was lost, or nothing could be saved in it for 5m | critical |
| `SubfluxKeyFileMissing` | for 5m, the key file is gone, belongs to another subflux, is an older copy or cannot be used, so no stored password or key opens | critical |
| `SubfluxLoginServiceSilent` | for 15m, the single sign-on provider has not said for three days whether people are still there | warning |
| `SubfluxBackupStale` | backups are on and none has succeeded for 50 hours, on an instance that has run for an hour, for 15m | warning |
| `SubfluxSettingRefused` | subflux has refused a saved setting for 15m, so what needs it is paused | warning |
| `SubfluxAdminSocketFailed` | the admin socket could not be opened at start, for 15m | warning |
| `SubfluxJobRecordsUnsaved` | finished jobs have waited 15m to be stored, while the database itself is writable | warning |
| `SubfluxSubtitleWritesWaiting` | subtitle writes have waited 15m for their media folders, while no media root is unreadable | warning |
| `SubfluxSiteDataStale` | data a subtitle site needs has failed to refresh for 15m | warning |
| `SubfluxSourceDegraded` | a media source subflux reaches has reported a problem for 15m | warning |
| `SubfluxSeriesOrderUnread` | the episode list of a series could not be read for 15m, so its new and renumbered episodes wait | warning |
| `SubfluxMediaServerUnusable` | a media server could not be set up, reached or used for 15m | warning |
| `SubfluxTrustedProxiesUnverifiable` | the host's default gateway addresses could not be read or watched for 15m, so no listed network is trusted | warning |
| `SubfluxTLSRootExpiring` | the local TLS root has been inside its last 90 days for 15m | warning |
| `SubfluxTLSReissueFailing` | re-issuing the HTTPS certificate has failed for 15m, longer than one retry | warning |

`SubfluxDown` asks two things, because neither covers the other. `up == 0` catches a configured target that is failing and keeps its labels. `absent(up{job="subflux"})` catches a target that no longer exists, such as a dropped scrape target, a removed scrape config, or a deleted Kubernetes pod or ServiceMonitor. Keep the job matcher exact. A regex `absent()` asks whether any matching target is up, so one healthy replica hides every failed one, and its result carries no `job` label to route on.

`SubfluxDown` pins `job="subflux"`, because it reads the synthetic `up` series and a bare `up == 0` would fire on every unrelated target in your Prometheus. Set that matcher to whatever your scrape config calls subflux. The rules that read subflux's own metrics carry no job matcher and fire for each instance on its own, with its `job` and `instance` labels.

### Condition codes

Each condition subflux reports is one `subflux_condition` series for each subject it can be about. Its `code` decides which rule pages for it:

| Code | What it means | Rule |
| --- | --- | --- |
| `settings_invalid` | this version of subflux no longer takes a value of a section of the settings, so what needs it is paused. The `id` names the section; save it again | `SubfluxSettingRefused` |
| `searches_paused` | somebody has halted the searches for more than a day | none |
| `job_records` | finished jobs are not yet stored | `SubfluxJobRecordsUnsaved`, unless a database has a problem on the same instance |
| `store_unreadable` | a database does not open. The `reason` fact says why, and so does `reasons` in the log line `store.file.open_failed` while nobody can sign in: `damaged`, `missing`, `log_alone`, `log_missing`, `copied`, `newer`, `next_start`, `no_access`, `full`, `read_only` or `other`. [What helps](database-maintenance.md#when-a-database-cannot-be-opened) | `SubfluxStoreWriteFailing` |
| `store_saves_failing` | for two minutes, the disk has refused every save in the database its `id` names, `subflux` for the library or `accounts` | `SubfluxStoreWriteFailing` |
| `store_gone` | the file of the database, or its disk, went away while subflux ran. Nothing is saved until it is back | `SubfluxStoreWriteFailing` |
| `store_lost` | the databases were gone at a start, or a folder for backups gave an error at the first one, and subflux has made empty ones. No backup is made until somebody has chosen. [When the databases are gone](database-maintenance.md#when-the-databases-are-gone) | `SubfluxStoreWriteFailing` |
| `store_damaged` | the nightly look through the database has found damage. [Bring back a backup](database-maintenance.md#bring-one-back) | `SubfluxStoreWriteFailing` |
| `store_end_unknown` | nobody knows whether the last save is on the disk. subflux ends, and its next start reads what is there | `SubfluxStoreWriteFailing` |
| `store_disk_low` | the disk has less room than the database is large, or less than 256 MB, so an update or a backup may not fit | none |
| `store_log_long` | the log of the database does not get shorter, because the disk is slow or a read stays open | none |
| `store_limit_near`, `store_limit_reached` | never raised: subflux gives its databases no limit | none |
| `key_file_missing` | the key file is gone while something is sealed with its key, so no stored password or key opens. No source, site or media server asks for its key again meanwhile. The `path` fact says where the file has to be, and [When the key file is gone](database-maintenance.md#when-the-key-file-is-gone) what to do | `SubfluxKeyFileMissing` |
| `key_file_foreign` | the key file belongs to another subflux, such as after a mix-up of two folders | `SubfluxKeyFileMissing` |
| `key_file_unusable` | the key file is there, and subflux cannot read a key out of it. The `reason` fact says why: `damaged`, `wrong_owner`, `no_access` or `other` | `SubfluxKeyFileMissing` |
| `key_file_older` | the key file is a copy from before the key was changed. The `later_key_at` fact says since when subflux has had the key that is needed | `SubfluxKeyFileMissing` |
| `data_reach_wide` | everybody on the machine can read what the `id` names: `key` for the key file, `databases`, or `backup_folder`. Take the rights of others away, such as with `chmod -R o-rwx` on that folder. On a share, its server sets them | none |
| `login_service_silent` | the single sign-on provider has not said for three days whether people are still there. The `signed_out_at` fact says when the first of the `people_count` people are signed out | `SubfluxLoginServiceSilent` |
| `login_service_not_asked` | the provider does not let subflux ask whether people are still there, so they sign in through it again once a week. [Single sign-on](hardening.md#single-sign-on) says what to set there | none |
| `backup_folder_gone` | the folder you chose for the backups is not there, such as a share that is not mounted | none; `SubfluxBackupStale` pages when no backup succeeds for 50 hours |
| `backup_failed` | the last try to make a backup has failed. The next one comes after 15 minutes | as above |
| `backup_late` | a nightly backup is more than two hours late | as above |
| `backup_old_stay` | an old backup cannot be removed, so the folder grows | none |
| `admin_socket` | the admin socket could not be opened, such as in a `/data` that is a folder of macOS or Windows | `SubfluxAdminSocketFailed` |
| `pending_writes` | subtitle changes wait to be written | `SubfluxSubtitleWritesWaiting`, unless `media_root` is active on the same instance |
| `site` | a subtitle site rejected its credentials or cannot be reached | `SubfluxSiteUnusable` |
| `site_data` | data a subtitle site needs, such as AnimeTosho's anime map, could not be refreshed | `SubfluxSiteDataStale` |
| `source` | a media source cannot be reached or needs attention. When a catalogue refused its token in subflux's settings, the condition's `catalogue` fact names it, so you know which token to fix, and its `series` fact names a series that waits for it. | `SubfluxSourceUnreachable` while `subflux_source_reachable` is 0, else `SubfluxSourceDegraded` |
| `series_order` | the episode list of a series in this media source cannot be read. subflux goes on with the episodes it knows, and the new and renumbered ones wait. The `series` fact names one such series, `other_count` says how many more there are, and `held` in `sources.list` names them. Refreshing the series in its source brings most of them back | `SubfluxSeriesOrderUnread` |
| `media_server` | a media server cannot be reached or refuses subflux | `SubfluxMediaServerUnusable` |
| `media_root` | a media root cannot be read or written. The `reason` fact says why: `not_mounted`, `missing`, `empty`, `full`, `denied`, `silent` or `failed`. [Missing and unmounted media](how-it-works.md#missing-and-unmounted-media) explains them | `SubfluxMediaUnavailable` |
| `media_folder` | a folder takes no subtitle. The `reason` fact says why: `full` when its disk has no room, or `denied` when subflux may not write there, although it may in the rest of the media root. The `folder` fact names the first such folder and `other_count` says how many more there are. subflux tries each again every 5 minutes, and searches for their videos once they take files | `SubfluxMediaUnwritable` |
| `settings_unconfirmed` | a backup was brought back, or subflux goes by a value nobody has saved, so no old backup is deleted until somebody has confirmed the settings. The `effects` fact says `deletes` | none |
| `trusted_proxies_refused` | never raised: subflux checks each trusted proxy when you save it | none |
| `trusted_proxies_unverifiable` | the host's default gateway addresses cannot be read or watched while `trusted_proxies` lists a network, so no listed network is trusted. A proxy listed by its address is | `SubfluxTrustedProxiesUnverifiable` |
| `tls_root_expiring` | the local TLS root expires within 90 days. Its `not_after_at` fact is when, and its `root_fingerprint` fact is the root's SHA-256 fingerprint. Rotate it in the five steps of [Rotating the root](https.md#rotating-the-root) | `SubfluxTLSRootExpiring` |
| `tls_reissue_failed` | re-issuing the HTTPS certificate failed, and the previous one is still served | `SubfluxTLSReissueFailing` |
| `tls_leaf_file_unwritten` | a write of the HTTPS certificate to `/data/tls/leaf.pem` failed, as [The local root and the serving certificate](https.md#the-local-root-and-the-serving-certificate) explains | none |
| `tls_candidate_root_invalid` | the staged candidate root, `/data/tls/root.candidate.pem`, does not load; see [Rotating the root](https.md#rotating-the-root) | none |
| `host_list_refused` | never raised: subflux checks each host name when you save it | none |
| `host_list_empty` | never raised: subflux with no host name is reached by its IP address | none |
| `host_setting_refused` | never raised: subflux checks each host name when you save it | none |

`searches_paused` pages nobody, since somebody wanted it, and `login_service_not_asked` neither, since some providers cannot be asked. `tls_leaf_file_unwritten` and `tls_candidate_root_invalid` page nobody either, since the certificate in use still serves and the status header shows both. The codes of the backups page nobody either, since `SubfluxBackupStale` reads the backup series instead: one failed backup that the next try repairs pages nobody, and an instance that never made a backup pages once it has run an hour. `job_records` and `pending_writes` usually follow from a database or media root fault, so each stays quiet while its cause is active on the same subflux instance, and that cause pages once.
