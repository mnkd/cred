# ADR-010: Support only Apple silicon Macs on macOS 26 or later

## Status

Accepted

## Context

Until now, cred's supported platforms were never decided; they followed from the build.

- Architecture: releases shipped both `arm64` and `amd64`, because GoReleaser was set up with both. Intel Macs were never a target
- macOS version: plain Go set the minimum. When the Swift bridge of ADR-009 arrived, the Makefile set its deployment target to the oldest macOS that Go's linker targets (13.0 with Go 1.27), only so that the bridge would not raise that minimum. No one chose macOS 13 for its users

ADR-009 says the lowest supported macOS is set by the Apple APIs the bridge uses. Keeping Go's minimum means every newer API in the bridge needs an `@available` check and a fallback for older systems, for platforms that cred does not aim at.

The development machine and CI (`macos-latest`, which is `macos-26-arm64`) both run macOS 26 on Apple silicon, so nothing older is tested.

### Options considered

1. **Keep following Go's minimum** — runs on the most Macs, but the bridge carries availability checks for systems that are never tested, and the minimum moves whenever the Go toolchain changes
2. **Require macOS 26 or later on Apple silicon** — matches what is built and tested; older Macs cannot run new releases

## Decision

Support only Apple silicon Macs running macOS 26 or later (option 2).

- Releases build `darwin/arm64` only, and the Swift bridge is built for `arm64` only
- `MACOS_MIN` in the Makefile is `26.0`. It is cred's own minimum, not derived from Go, and `.goreleaser.yml` and `README.md` follow it
- The Homebrew cask declares the same minimum with `depends_on macos: :tahoe`, and `depends_on arch: :arm64`, which GoReleaser writes when only `arm64` is built

Revisit this decision if any of these happens:

- Someone needs cred on an older macOS, and the bridge's APIs are available there
- A later macOS adds an API that the bridge needs; raise the minimum then instead of adding an `@available` fallback

## Consequences

- Macs on macOS 15 or earlier, and Intel Macs, cannot run new releases. Versions already installed keep working
- On those Macs, `brew upgrade` reports an error for cred on every run once a release requires macOS 26, and exits with a failure. Users can keep the installed version and ignore the error, or uninstall cred
- `brew install` refuses older systems instead of installing a binary that fails to launch
- The Swift bridge can use macOS 26 APIs without `@available` checks
- A new Go toolchain no longer lowers or raises cred's minimum by itself. `MACOS_MIN` must still be at or above the oldest macOS that the Go version in use supports, so check it when Go is updated
- This refines ADR-009's consequence: the minimum is set by this decision, and the bridge may use only APIs available on it
