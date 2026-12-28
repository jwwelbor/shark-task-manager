# Tech Stack

**Project**: Shark Task Manager
**Generated**: 2026-03-02 (Core Language, Direct Dependencies, Build Flags, and Quality Gate refreshed 2026-12-28)
**Track**: Brownfield

## Core Language

| Component | Version | Notes |
|-----------|---------|-------|
| **Go** | 1.26.0 (`go.mod`) | Statically typed, compiled (`toolchain go1.26.12`) |

## Direct Dependencies

| Package | Version | Purpose |
|---------|---------|---------|
| `github.com/spf13/cobra` | v1.10.2 | CLI framework — command hierarchy, flags, lifecycle hooks |
| `github.com/spf13/viper` | v1.21.0 | Configuration — reads `.sharkconfig.json`, env vars |
| `modernc.org/sqlite` | v1.64.0 | Pure-Go SQLite driver (no CGo required) |
| `github.com/tursodatabase/libsql-client-go` | v0.0.0-20260528064733-9d5d30a29a60 | Turso cloud SQLite — multi-machine database access |
| `github.com/pterm/pterm` | v0.12.85 | Terminal UI — colored output, tables, progress bars |
| `github.com/stretchr/testify` | v1.12.1 | Testing — assertion library (`assert`, `require`) |
| `golang.org/x/term` | v0.49.0 | Terminal control — raw mode, window size |
| `golang.org/x/text` | v0.45.0 | Text processing — unicode, slug generation |
| `gopkg.in/yaml.v3` | v3.0.1 | YAML — task file frontmatter parsing |

## Database

### SQLite (Local — Default)

- **File**: `shark-tasks.db` (project root)
- **WAL Mode**: Write-Ahead Logging for concurrent reads
- **Foreign Keys**: Always enabled (`PRAGMA foreign_keys = ON`)
- **Cache**: 64MB in-memory (`cache_size = -64000`)
- **Busy Timeout**: 5 seconds
- **Memory-Mapped I/O**: 30GB mmap_size
- **Full-Text Search**: FTS5 built into pure-Go `modernc.org/sqlite` (no `-tags "fts5"` build flag required)
- **Configuration**: `internal/db/db.go`

### Turso (Cloud — Optional)

- **Protocol**: libsql over WebSocket
- **URL Format**: `libsql://shark-tasks-org.turso.io`
- **Auth**: Token file or `TURSO_AUTH_TOKEN` env var
- **Configuration**: `.sharkconfig.json` `database.backend: "turso"`
- **Use Case**: Multi-machine shared state

### Schema

| Table | Purpose |
|-------|---------|
| `epics` | Top-level organizational units |
| `features` | Features within epics |
| `tasks` | Atomic work items |
| `task_history` | Status change audit trail |
| `entity_notes` | Structured notes on entities |
| `task_relationships` | Task dependency graph |
| `documents` | Related document tracking |
| `work_sessions` | Development session tracking |
| `ideas` | Idea pipeline |

## Build & Quality Tools

| Tool | Version | Purpose | Command |
|------|---------|---------|---------|
| **Make** | System | Build orchestration | `make build`, `make shark` |
| **golangci-lint** | v2.9.0 | Static analysis | `make lint` |
| **gofmt** | Stdlib | Code formatting | `make fmt` |
| **go vet** | Stdlib | Static analysis | `make vet` |
| **air** | Latest | Hot-reload dev server | `make dev` |

### Build Flags

```bash
# Standard build (matches Makefile build / shark targets)
go build -ldflags "-X main.BuildDate=$(date -u +%Y-%m-%d) -X main.GitCommit=$(git rev-parse --short HEAD)" -o bin/shark cmd/shark/main.go
```

## Quality Gate

The commands an agent must run before advancing work. All are mandatory.

| Step | Command | When |
|------|---------|------|
| File length | `make check-file-length BASELINE="${BASELINE:-$(if git merge-base HEAD main 2>/dev/null; then :; else git merge-base HEAD origin/main; fi)}"` | first pre-check before format, vet, lint, any full suite, or code review |
| Format | `make fmt` | before commit |
| Vet | `make vet` | before commit |
| Lint | `make lint` | before commit |
| Unit tests | `make test` | before advancing |
| Full suite | `make check-file-length BASELINE="${BASELINE:-$(if git merge-base HEAD main 2>/dev/null; then :; else git merge-base HEAD origin/main; fi)}" && make fmt && make vet && make lint && make test` | before finishing a feature |

- **Baseline resolution (`File length`):** Use the parent-supplied base commit (`BASELINE=<base commit>`) when provided; otherwise resolve `git merge-base HEAD main` (or `origin/main` if local `main` is absent).
- **Worktree & legacy-overage rules (`File length`):** Evaluates the complete selected worktree (`CANDIDATE=WORKTREE`, covering staged, unstaged, and untracked Go source and test files). Fails when a new Go file exceeds 500 lines, an existing file crosses 500 lines, or a file already over 500 lines grows relative to `BASELINE`; an already-over-limit file that stays the same length or shrinks passes the precheck. Whole-file Craft Rubric limits and recorded exceptions in [`docs/architecture/coding-standards.md`](coding-standards.md#quality-limits) still govern every edited file.
- **Failure / cannot-run rule:** Preserve bounded command output and `baseline` / `candidate_tree` identity. If `make check-file-length` or any required gate command fails or cannot run, recommend the configured `fail` outcome immediately — do **not** start any later broader suite command or any review dispatch.

## CI/CD

- **Platform**: GitHub Actions (`.github/workflows/`)
- **Workflows**: `ci.yml` (test/build/lint), `release.yml`, `release-test.yml`
- **Test Matrix**: Ubuntu, macOS, Windows (amd64)
- **Coverage**: Uploaded to codecov.io

## Entry Points

| Binary | Source | Purpose |
|--------|--------|---------|
| `bin/shark` | `cmd/shark/` | Main CLI tool |
| `bin/shark-task-manager` | `cmd/server/` | HTTP API server |

## Configuration

- **Primary**: `.sharkconfig.json` (JSON, project root)
- **Sections**: database, workflow, status_metadata, templates, viewer
- **Auto-detection**: Project root found by walking up to `.sharkconfig.json`, `shark-tasks.db`, or `.git/`
- **Profiles**: Basic (5 statuses) or Advanced (19 statuses)

## Rationale

| Decision | Why |
|----------|-----|
| **Go** | Fast compilation, static typing, single binary deployment, strong stdlib |
| **SQLite** | Zero-config, embedded, excellent Go support, WAL for concurrency |
| **Cobra/Viper** | Industry-standard Go CLI framework, auto-generated help, config management |
| **pterm** | Rich terminal output without heavy dependencies |
| **Turso** | Cloud SQLite for team collaboration without infrastructure overhead |
| **Constructor DI** | Compile-time safe, no reflection, explicit dependencies |
