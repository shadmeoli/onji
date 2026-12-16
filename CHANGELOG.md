# Changelog

All notable changes to Onji are listed here. Tags follow
`v<major>.<major-addition>.<patch>` (see the Versioning section of the README).
Each release is published on `master`, and the same commit is published on
`beta` with a `-beta` suffix.

## [v0.1.1-gabimaru] - 2026-12-16

Prerelease on `beta`: `v0.1.1-gabimaru-beta`.

### Fixed

- A failed command on a live SSH connection no longer drops its tunnels.
  Forwards live inside the SSH master, so `onjid` tears them down only when the
  master itself has died. Otherwise the host reports `error` and keeps every
  working tunnel (#1).
- One service that fails to forward no longer stops the rest of the host's
  scan. Each failure is marked `failed` and reported, and the other services
  are still forwarded (#4).
- When `onjid` removes services that are gone, it now goes through the forwards
  that are actually active instead of the last scan's records, so no tunnel is
  left orphaned (#4).
- A scan stops forwarding as soon as the connection is lost, instead of trying
  each remaining service on a dead master (#4).
- `Endpoint.Close` now reports an error from closing the instance lock file
  instead of dropping it.
- SSH command errors now read `ssh: <stderr>: exit status N` and drop the empty
  `: ` suffix when ssh wrote nothing to stderr.

### Changed

- `tunnel.Manager.Get` is renamed to `Lookup`.
- The code now follows the Google Go style guide: package and doc comments on
  every package and exported name, and an explanation for each error that is
  deliberately ignored (#2).

### Added

- A devcontainer for development (`.devcontainer/`).

## [v0.0.1] - 2026-11-09

First release. `onjid` watches services on configured SSH hosts and forwards
their listening ports to `127.0.0.1`. `onji` is the terminal UI and CLI.
Prerelease on `beta`: `v0.0.1-beta`.

[v0.1.1-gabimaru]: https://github.com/shadmeoli/onji/compare/v0.0.1...v0.1.1-gabimaru
[v0.0.1]: https://github.com/shadmeoli/onji/releases/tag/v0.0.1
