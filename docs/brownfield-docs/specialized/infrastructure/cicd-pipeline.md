# CI/CD & Release Infrastructure

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:08:00-06:00

Shark's build, quality-gate, and multi-platform release automation is implemented in GitHub Actions (`.github/workflows/`), GoReleaser v2 (`.goreleaser.yml`), `Makefile`, and repository-local Go/shell lint scripts (`scripts/`).

---

## 1. Continuous Integration Workflow (`.github/workflows/ci.yml`)

- **Triggers:** `push` to all branches (`['*']`); `pull_request` to `main`.
- **Permissions:** `contents: read`.
- **Jobs (4):**
  1. **`test` (`ubuntu-latest`, 25m timeout):**
     - Installs Go from `go.mod` (`actions/setup-go@v5`, module cache enabled).
     - Runs coverage pass across all packages with test files (`go test -v -coverprofile=coverage.out $pkgs`).
     - Uploads `coverage.out` via `codecov/codecov-action@v3` *(deprecated major; `fail_ci_if_error: false`)*.
     - Runs `make test-bench` (`go test -v -tags=benchcontracts ./tests/contracts/...`, 103 contract test files).
  2. **`build` (3-OS matrix: `ubuntu-latest`, `macos-latest`, `windows-latest`, 10m timeout):**
     - Installs `make` via Chocolatey on Windows.
     - Runs cross-OS portability tests: `go test ./scripts -run "^TestTC00(1MakeBoundaryPartitions|3MakeUnusualNames)$" -count=1` and `go test ./internal/fileops`.
     - Compiles `cmd/shark/main.go` and verifies output artifact.
  3. **`lint` (`ubuntu-latest`, `fetch-depth: 0`, 10m timeout):**
     - Pass 1: `golangci-lint` with `.golangci.yml` (standard linters + `staticcheck` all minus `QF*`/`ST*`; `errcheck` excluded on `_test.go` and standard `Close`/`Remove`/`fmt.Fprint*`).
     - Pass 2: `golangci-lint --config=.golangci-limits.yml --whole-files` enforcing `funlen <= 50 lines` and `gocyclo <= 10` on every function in files changed since commit `4745edab4597ed0ee9ff9f36fec22acc6dd203f6`.
     - Pass 3 & 4: Repeats both lint passes with `--build-tags=benchcontracts ./tests/contracts/...`.
     - *Gap:* `Makefile`'s `make lint` also runs `./scripts/lint-positional-selection.sh`, which is not invoked in `ci.yml`'s `lint` job; `govulncheck` is not yet configured in CI.
  4. **`ci-success` (`needs: [test, build, lint]`, `if: always()`):** Enforces that all three upstream jobs succeeded.

---

## 2. Release Pipeline (`.github/workflows/release.yml` + `.goreleaser.yml`)

- **Trigger:** Pushing any tag matching `v*` (latest tag: `v2.0.1`).
- **Permissions:** `contents: write`.
- **Stage 1 — `test` (`ubuntu-latest`, 10m timeout):**
  - Runs `go test -v -p=1 ./...` *(serialized package execution — timeout risk as test suite grows)* and `go build -v ./cmd/shark/main.go`.
- **Stage 2 — `release` (`needs: test`, 10m timeout):**
  - Installs `build-essential`, `gcc-aarch64-linux-gnu`, `libc6-dev-arm64-cross`, `rpm`.
  - Runs `goreleaser/goreleaser-action@v6` (`~> v2`, `release --clean`) using `GITHUB_TOKEN`, `HOMEBREW_TAP_TOKEN`, and `SCOOP_BUCKET_TOKEN`.
  - Uploads `dist/*.tar.gz`, `*.zip`, `*.deb`, `*.rpm`, `checksums.txt` as workflow artifacts (5-day retention) even on failure.

### GoReleaser Build & Distribution Matrix (`.goreleaser.yml`)

| Platform | `CGO_ENABLED` | Archive / Package | Distribution Channel |
|---|---|---|---|
| `linux/amd64` | `1` *(legacy — `modernc/sqlite` is pure Go)* | `.tar.gz`, `.deb`, `.rpm` (`nfpms`) | GitHub Draft Release, Homebrew |
| `linux/arm64` | `1` (GCC cross-compiler) | `.tar.gz`, `.deb`, `.rpm` (`nfpms`) | GitHub Draft Release, Homebrew |
| `darwin/amd64`, `darwin/arm64` | `0` | `.tar.gz` | GitHub Draft Release, Homebrew (`jwwelbor/homebrew-shark`) |
| `windows/amd64` | `0` (`windows/arm64` ignored) | `.zip` | GitHub Draft Release, Scoop (`jwwelbor/scoop-shark`) |

*Release binaries strip symbols (`-s -w`), inject `-X main.Version={{.Version}}`, generate SHA-256 `checksums.txt`, and create a **draft** GitHub release for manual review/publish.*
*(Note: `.goreleaser.yml` builds only `cmd/shark/main.go`; `cmd/server`, `cmd/dbdump`, and `cmd/dbrestore` are built locally via `Makefile` / `go build` and are not packaged in GoReleaser releases.)*

---

## 3. Local Developer Automation (`Makefile`, `.air.toml`, `scripts/`)

- **`Makefile` Key Targets:** `make shark` (`bin/shark` with `BuildDate`/`GitCommit` ldflags), `make build` (`bin/shark-task-manager` + `bin/shark`), `make install-shark` (updates all `shark` copies on `PATH` or `~/go/bin`), `make test`, `make test-bench`, `make lint`, `make fmt`, `make vet`, `make check-file-length BASELINE=<commit>` (500-LOC limit via `scripts/check_file_length.go`).
- **Warning in `Makefile` (`clean` target):** `make clean` runs `rm -f *.db *.db-shm *.db-wal`, which **deletes production `shark-tasks.db`** (`CLAUDE.md` explicitly warns developers never to run `make clean`!).
- **Hot Reload:** `.air.toml` configures `air` for local `cmd/server` development (`make dev`).

---

## Related Documents

- [CI/CD Pipeline Diagram](../../diagrams/architecture/cicd-pipeline.md)
- [Environment Configuration](environment-configuration.md)
- [Technical Debt — Outdated Components](../../technical-debt/outdated-components.md)
