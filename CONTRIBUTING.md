# Contributing to subflux

The [shared rules](https://github.com/cplieger/.github/blob/main/CONTRIBUTING.md) for commits, releases, synced files and checks apply here.

## Rules

- Every provider sends its requests through the `provider.Client` its entry's `New` receives: `Do`, `DoNoRedirect`, or `HTTPClient` for a library that takes an `*http.Client`. That client holds the SSRF checks, the host pin and the redirect policy, and `TestProviderHTTP` fails on a provider package that builds its own `net/http` client or transport.
- Rename or relabel a metric in the same commit as the alert rules in `alerts/promql.yaml` that read it. A rule over a series subflux no longer exports stays silent, and `TestAlertRules` (`internal/app/alerts_test.go`) fails on it.
- Write a file the server keeps with `github.com/cplieger/go/filesafe`, never `os.WriteFile`. A plain write can leave a half-written file after a crash.
