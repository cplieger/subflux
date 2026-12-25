# Monitoring

## Health

The container asks itself every 30 seconds, with `/subflux health`. It is healthy while the app answers and no work hangs that only a restart ends, as on a disk that never answers. A source that is away or a refused key does not make it unhealthy: a restart would repair none of that. Those are problems.

## Problems

`problems.list` says what is wrong right now, and `/metrics` has each as `subflux_condition{code,id}`: 1 while it lasts, 0 when all is well.

| Code | What it means | What helps |
| --- | --- | --- |
| `source_unreachable` | A source does not answer, so new films are not noticed | Its address and key in `sources` |
| `source_empty` | A source lists no film any more, although it did. Nothing was forgotten | If it is right: `read.start` with `emptied` |
| `folder_away` | A media folder is not there, or empty like a disk that is not mounted | Mount it. What is to be saved waits |
| `folder_unknown` | A source names folders that are in none of your media folders, or that hold none of its videos | `sources.list` says which: give the source the name they have here in `paths`, or add them to `folders` |
| `server_unreachable` | A Plex or Jellyfin does not answer or refuses its key, so it does not show new subtitles yet | Its address and key in `servers`. It is told as soon as it answers |
| `server_folder_unknown` | A Plex or Jellyfin has no library with the folder of a new subtitle | Give the folder its name there in `paths` of `servers` |
| `site_refuses` | A site refuses your key and is asked no more | Another key, or `sites.restart` |
| `setting_unusable` | A part of the settings cannot be used and is switched off | Save that section again |
| `copy_failed` | The copy of last night could not be made | Space and rights in `/config/copies` |
| `callers_unseen` | The app cannot see where people come from | A secret for the proxy, see [Security](hardening.md#a-proxy-in-front) |

## Numbers

`/metrics` answers on port 8375, inside the container only until you set `SUBFLUX_OPS=0.0.0.0:8375` and, in `SUBFLUX_OPS_NAMES`, the name Prometheus asks it by, such as `subflux`. Whoever reaches that port reads the numbers, so do not publish it to the internet.

Beside the problems there are `subflux_build_info`, `subflux_http_requests_total` and `subflux_http_request_duration_seconds` by route, and the usual numbers of the process.

## Alerts

Load [`alerts/promql.yaml`](../alerts/promql.yaml) into Prometheus or the Mimir ruler, and set `job="subflux"` to the name of your scrape job.

| Alert | When it fires |
| --- | --- |
| `SubfluxTargetDown` | No scrape worked for 15 minutes |
| `SubfluxTargetAbsent` | subflux is no scrape target any more |
| `SubfluxHTTP5xx` | More than 5 requests in 10 minutes ended in an error of the app |
| `SubfluxProblem` | One of the problems above has lasted 15 minutes; its code is in the alert |

### From Prometheus to your phone

subflux sends no messages itself. Prometheus reads its numbers, and [Alertmanager](https://prometheus.io/docs/alerting/latest/alertmanager/) tells you, by mail or by any service that takes a web request. In `prometheus.yml`:

```yaml
rule_files: [/etc/prometheus/subflux.yaml] # alerts/promql.yaml of this repository
scrape_configs:
  - job_name: subflux
    static_configs:
      - targets: ["subflux:8375"]
alerting:
  alertmanagers:
    - static_configs:
        - targets: ["alertmanager:9093"]
```

And in `alertmanager.yml`, here with a mail:

```yaml
route:
  receiver: me
  group_by: [alertname, job] # one message for all that is wrong at the same time
  group_wait: 1m
  repeat_interval: 24h
receivers:
  - name: me
    email_configs:
      - to: you@example.org
        from: alerts@example.org
        smarthost: smtp.example.org:587
        auth_username: alerts@example.org
        auth_password_file: /run/secrets/smtp
        send_resolved: true # say when it is over, too
```

For a chat put `discord_configs`, `slack_configs` or `webhook_configs` in place of `email_configs`; the [list of receivers](https://prometheus.io/docs/alerting/latest/configuration/#receiver-integration-settings) shows what each takes.

The log is text on the standard output. It names no path, no key and no film, so you can show it to somebody who helps you.
