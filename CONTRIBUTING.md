# Contributing to subflux

The [shared rules](https://github.com/cplieger/.github/blob/main/CONTRIBUTING.md) for commits, releases, synced files and checks apply here.

## Rules

- Every provider sends its requests through the `provider.Client` its entry's `New` receives. That client holds the SSRF checks, the host pin and the redirect policy, and `TestEverySiteUsesTheClientItIsGiven` fails on a package of a site that builds its own.
- Only `internal/disk` touches a media folder. Each change there is a plan that is written down first, and a test kills it at every step.
- What is kept in `internal/store` changes its form only with a step from the old one; `TestTheFirstForm` fails without.
- `tests/walk.sh` plays a day with the whole app, an invented Radarr and an invented site. Run it before a pull request; it needs ffmpeg, jq, curl and python3.
