# Plan 027: Support only Apple silicon Macs on macOS 26 or later

## Problem

Releases ship an `amd64` build that no one targets, and the Swift bridge is built as a universal library only to support it. cred's minimum macOS (13.0) was copied from Go's linker so that the bridge would not raise it, not chosen for users. ADR-010 decides to support only Apple silicon Macs on macOS 26 or later.

## Solution

1. Drop `amd64`
   - `.goreleaser.yml`: `builds[].goarch` is `arm64` only
   - `Makefile`: `make swift` compiles one `arm64` object and archives it with `ar`, without the per-architecture loop and `lipo`
   - The Makefile exports `GOARCH=arm64` and `CGO_ENABLED=1`, so an x86_64 Go toolchain still builds an `arm64` binary instead of failing to link
2. Raise the minimum to macOS 26
   - `MACOS_MIN` in the Makefile is `26.0`, and `.goreleaser.yml` passes the same value in `CGO_CFLAGS` and `CGO_LDFLAGS`
   - The library depends on the Makefile, so a change to `MACOS_MIN` rebuilds it
3. Declare the minimum in the Homebrew cask
   - GoReleaser has no field for it, so `custom_block` adds `depends_on macos: :tahoe` inside `on_macos`
   - A top-level `depends_on macos:` is rejected by Homebrew next to the `depends_on :macos` that GoReleaser writes
   - GoReleaser adds `depends_on arch: :arm64` by itself when only `arm64` is built
4. Silence ld's duplicate library warning
   - Go records `CGO_LDFLAGS` for every cgo package, `runtime/cgo` included, so the final link names the library twice
   - Add `-Wl,-no_warn_duplicate_libraries` to `CGO_LDFLAGS`
5. Docs
   - `README.md` states the requirement under Installation
   - ADR-010 records the decision

## Verification

- `make clean && make build && make test && make lint` pass, with no `ld` warning
- `lipo -archs` prints `arm64` for `build/swift/libcredenclave.a` and `cred`
- `otool -l cred | grep -A4 LC_BUILD_VERSION` shows `minos 26.0`
- `GOARCH=amd64 make build` still builds an `arm64` binary
- `goreleaser release --snapshot --clean --skip=publish,notarize,sign,announce` builds only the `arm64` archive, and the generated cask has `depends_on macos: :tahoe` and `depends_on arch: :arm64`
