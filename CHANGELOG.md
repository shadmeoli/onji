# Changelog

All notable changes to Onji are listed here. Tags follow
`v<major>.<major-addition>.<patch>` (see the Versioning section of the README).
Each release is published on `master`, and the same commit is published on
`beta` with a `-beta` suffix.

## [v0.3.0-beta] - 2026-12-24

Prerelease on `beta` only.

### Added

- Container ports are now found from the host by reading `/proc/<pid>/net/tcp`
  and `tcp6`, so slim images without Python or a shell work.

### Changed

- Services on container hosts are listed without a process name or PID, and
  can't be stopped from the services list. The process view still can, and still
  needs Python 3.9+ in the container.
- SSH hosts are unchanged.

## [v0.2.1-sagiri] - 2026-12-24

Prerelease on `beta`: `v0.2.1-sagiri-beta`.

### Fixed

- `onji` no longer panics with `index out of range` when the terminal is resized
  from 100 or more columns to fewer while services are listed. Opening the
  process view with `p` or `tab` could crash the same way and is fixed too.

## [v0.2.0-sagiri] - 2026-12-17

Prerelease on `beta`: `v0.2.0-sagiri-beta`.

### Added

- Local Docker containers as hosts. Set `"container": "NAME"` on a host instead
  of `"ssh"`, and `onjid` watches that container without SSH: it discovers its
  listening services, forwards them to `127.0.0.1`, and reconnects when the
  container restarts (#6).
- `onjid` now relays the traffic for container hosts itself. Bytes are copied
  between sockets inside the kernel, and cancelling a forward closes its
  listener and every connection on it (#6).
- On rootless Docker, `onjid` reaches the container through a small helper that
  runs in the container's network namespace through `nsenter`. This path is
  experimental (#6).
- Discovery no longer needs `ss`. When it is missing, listening sockets are read
  from `/proc/net/tcp` and `/proc/net/tcp6`, so a container only needs
  Python 3.9+ (#6).

### Changed

- A host must set exactly one of `ssh` or `container`.
- `onji status --json` shows `container` for container hosts and leaves out
  `ssh` for them.

### Known limitations

- On rootful Docker, a service that listens only on the container's loopback is
  listed as forwarded but cannot be reached.
- Containers using host networking are not supported.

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

[v0.3.0-beta]: https://github.com/shadmeoli/onji/compare/v0.2.1-sagiri-beta...v0.3.0-beta
[v0.2.1-sagiri]: https://github.com/shadmeoli/onji/compare/v0.2.0-sagiri...v0.2.1-sagiri
[v0.2.0-sagiri]: https://github.com/shadmeoli/onji/compare/v0.1.1-gabimaru...v0.2.0-sagiri
[v0.1.1-gabimaru]: https://github.com/shadmeoli/onji/compare/v0.0.1...v0.1.1-gabimaru
[v0.0.1]: https://github.com/shadmeoli/onji/releases/tag/v0.0.1
