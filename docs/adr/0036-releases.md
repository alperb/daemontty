# 0036. Releases: tagged builds with checksums, and a dty image for CI

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The installer needs downloadable `dtyd` binaries it can verify. CI jobs need `dty` without building it, and GitLab runs job scripts inside the job's image. The tag ruleset ([0007](./0007-git-workflow.md)) means only the maintainer can create a release tag.

## Decision

- **Trigger:** `.github/workflows/release.yml` runs when a `v*` tag is pushed. Tags are protected, so only the maintainer cuts releases. The workflow:
  1. runs the race test suite;
  2. builds with `scripts/build-release.sh`. The binaries are static (`CGO_ENABLED=0`), stamped with the version (`-X main.version`), built with `-trimpath`, and stripped:
     - `dtyd` for linux amd64 and arm64;
     - `dty` for linux and darwin, amd64 and arm64;
  3. writes **`SHA256SUMS`**, which the installer verifies before installing anything;
  4. creates the GitHub release with all files attached;
  5. pushes **`ghcr.io/alperb/dty:<version>`** and `:latest` for linux amd64 and arm64.
- **The `dty` image** is Alpine with `ca-certificates`. GitLab CI runs job scripts with the image's shell, so a scratch image would not work, and `dty` needs CA certificates for https. It copies the already-built binaries, so the image and the release contain identical bytes.
- **Supply chain:** the only third-party actions are `actions/checkout` and `actions/setup-go`, pinned by SHA ([0018](./0018-ci-required-tests.md)). The image is built with the runner's Docker CLI. Write permissions (`contents`, `packages`) are granted to the release job only.
- `scripts/build-release.sh v0.1.0` produces the same `dist/` locally.

## Alternatives considered

- **GoReleaser.** A capable tool, but another dependency and config format for six binaries and one image.
- **A distroless or scratch image for `dty`.** Smaller, but unusable as a GitLab job image without a shell.
- **Docker's build actions** (`docker/build-push-action` and friends). More third-party code in a job that holds write tokens.

## Consequences

- Cutting a release means pushing a tag with the maintainer's bypass. Everything after that is automatic.
- Releases are not signed yet; checksums detect corruption and tampering in transit, but not a compromised release. Signing (cosign or minisign) can be added later without changing the file layout.
