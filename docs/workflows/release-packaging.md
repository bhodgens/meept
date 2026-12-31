Release packaging and pipeline for meept: container image, goreleaser
artifacts, and the release script. What is automated today, and what is
deliberately not yet.

## Container image (Dockerfile)

Multi-stage build:

- Builder: `golang:1.26-bookworm` (pinned), cgo enabled, `libasound2-dev`
  installed for the oto audio driver's ALSA headers.
- Runtime: `debian:bookworm-slim` with `libasound2`, `ca-certificates`,
  `curl` (for the healthcheck).
- Non-root user `meept`, `MEEPT_HOME=/home/meept/.meept`.
- Binaries: meept-daemon, meept, meept-lite installed to `/opt/meept/bin`
  (PREFIX=/opt/meept, mirroring the `make install-package` layout).
- Config templates (`config/*.json5`) copied into `$MEEPT_HOME` as
  `*.template` files; the image writes a small `meept.json5` overlay that
  turns the HTTP transport on and binds `0.0.0.0:8081` -- the code default is
  loopback `127.0.0.1:8081`, which is unreachable from outside a container.
- `EXPOSE 8081`; `HEALTHCHECK` curls `/api/v1/health` (auth-exempt path).
- Entrypoint `meept-daemon -f`.

Version stamping: build args VERSION/COMMIT/BUILD_TIME feed the same
`internal/version.{Version,Commit,BuildTime}` ldflags the Makefile wires.

Build:

    docker build -t meept:local .
    # stamped:
    docker build \
      --build-arg VERSION=$(git describe --tags --always --dirty) \
      --build-arg COMMIT=$(git rev-parse HEAD) \
      --build-arg BUILD_TIME=$(date -u +%Y-%m-%dT%H:%M:%SZ) \
      -t meept:local .

Run (mount a volume for state; the container home is ephemeral):

    docker run -p 8081:8081 -v meept-home:/home/meept/.meept meept:local

Note: cgo means the image is linux/amd64 or linux/arm64 native per build;
there is no cross-arch single-build shortcut without qemu/zig.

## .dockerignore

Excludes bin/, .git, ui/flutter_ui (Flutter GUI is not in the image),
coverage/test artifacts, `config/*.bak*`, dist/, docs.

## goreleaser (.goreleaser.yml)

- Builds meept-daemon, meept, meept-lite for linux/amd64, linux/arm64,
  darwin/arm64 (darwin/amd64 explicitly excluded via `ignore:`).
- ldflags match the Makefile: `-s -w` plus the three internal/version stamps
  (`{{.Version}}`, `{{.FullCommit}}`, `{{.Date}}`).
- tar.gz archives named `meept_<version>_<os>_<arch>.tar.gz` via an explicit
  `archives[].name_template` (`<version>` is the tag without its leading `v`,
  e.g. `meept_1.2.3_linux_amd64.tar.gz`), `checksums.txt`, SBOMs (syft) over
  archives.
- `overrides:` set `CC=aarch64-linux-gnu-gcc` for linux/arm64 so the linux
  leg cross-compiles on the x86_64 ubuntu CI runner.
- No `brews:` section -- no Homebrew tap exists; add one only when a tap repo
  exists.

CGO caveat: all three builds set CGO_ENABLED=1. darwin/arm64 builds must run
on a macOS arm64 host (host-native, fine); linux targets must run on Linux
with `libasound2-dev` present. Cutting every GOOS/GOARCH from one machine
requires a cross toolchain (zig cc / osxcross) wired into `before:` hooks --
not configured. The release workflow instead splits the targets across two
runners (ubuntu-latest for linux/amd64 + linux/arm64 via gcc-aarch64-linux-gnu
`overrides:`; macos-14 for darwin/arm64).

Validate + snapshot locally:

    goreleaser check
    ./scripts/release.sh                 # DRY_RUN=1 default: snapshot only

## Release script (scripts/release.sh)

`./scripts/release.sh` (env DRY_RUN defaults to 1):

- Refuses to run on a dirty tree (unstaged, staged, or untracked non-dist/).
- Re-runs the sanity build with the exact Makefile ldflags.
- DRY_RUN=1: `goreleaser release --snapshot --clean`; artifacts land in
  dist/, nothing is published.
- DRY_RUN=0 ./scripts/release.sh vX.Y.Z: verifies the tag exists and points
  at HEAD, then `goreleaser release --clean` (publishes; needs GITHUB_TOKEN).

A `build-release` Makefile target already exists and produces the same
stamped builds; the script intentionally does not depend on it (it must work
before/after Makefile refactors), so there is no Makefile change required by
this pipeline. If desired later, a thin `release` target could call this
script.

## Release CI workflow (.github/workflows/release.yml)

Triggers on `push` of tags matching `v*` and on `workflow_dispatch` with an
existing `tag` input. Permissions are least-privilege: workflow-level
`contents: read`; only the `publish` job gets `contents: write` +
`id-token: write`.

- `build` matrix: `ubuntu-latest` (linux/amd64 native, linux/arm64 via
  `gcc-aarch64-linux-gnu` + `overrides:`; installs `libasound2-dev` for cgo)
  and `macos-14` (darwin/arm64 host-native). Each leg rewrites
  `.goreleaser.yml`'s `goos` list to its own OS into a throwaway
  `.goreleaser.ci.yml` (goreleaser split/merge is Pro-only), runs
  `goreleaser release --clean --skip=publish` via
  `goreleaser/goreleaser-action`, installs syft for SBOMs, and uploads the
  `.tar.gz` + `.sbom.json` artifacts.
- Optional codesign/notarization in the darwin leg, gated on
  `HAS_APPLE_SECRETS` (computed from `APPLE_ID`, `APPLE_APP_PASSWORD`,
  `APPLE_TEAM_ID`, `APPLE_CERTIFICATE_P12`, `APPLE_CERTIFICATE_PASSWORD`,
  optional `APPLE_SIGN_IDENTITY`): imports the p12 into a temp keychain,
  codesigns the three binaries with hardened runtime, submits a zip to
  `notarytool --wait`, re-packs the archive. Missing secrets emit a
  `::notice::` and the build stays green with unsigned binaries.
- `publish` job: downloads both legs' artifacts, rebuilds one sorted
  `checksums.txt` over every archive + SBOM, installs cosign
  (`sigstore/cosign-installer`) and runs `cosign sign-blob --yes` keyless
  (GitHub OIDC) to produce `checksums.txt.sig` + `checksums.txt.pem`, then
  creates/updates the GitHub release with `gh release create` (idempotent
  `gh release upload --clobber` on reruns).

Unverified: the workflow has not yet run on a real tag; the notarization
branch has not run against Apple's notary service.

## What is NOT yet automated

- Code signing / notarization by default: wired as an optional, secret-gated
  step (unverified with real Apple credentials); without the Apple secrets
  macOS binaries ship unsigned and Gatekeeper warns. Windows is not a target.
- Container publishing: no registry push step (no CI job builds/pushes the
  image; no multi-arch manifest via buildx).
- Provenance / SLSA attestations beyond goreleaser's syft SBOM and the
  keyless cosign signature over `checksums.txt`.
- Homebrew tap: no tap repository exists; the goreleaser config deliberately
  has no `brews:` section.
- GUI (Flutter) payloads in goreleaser archives: the web/desktop GUI ships
  through `make install-package` separately and is not bundled into release
  archives.
