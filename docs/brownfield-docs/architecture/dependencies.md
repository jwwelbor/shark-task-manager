# Dependencies

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:42:00-06:00

## 1. Internal Dependencies

The Go compiler enforces a strictly acyclic package graph across all **93 packages** (`0` circular dependencies). Topological analysis of `go list -json ./...` reveals a **15-layer dependency hierarchy** (`Layer 0` leaf primitives to `Layer 14` `cmd/shark`).

### Internal Layer Dependency Diagram

```mermaid
flowchart BT
    L0["Layer 0–1: Pure Domain & Leaf Primitives<br/>models (fan-in 44), dbconn (23), repoerr (15),<br/>keys (11), repoutil (7), sharkdata (5), entitytype (5)"]
    L2["Layer 2–4: Config, DB, Routing & Sub-Repositories<br/>db (8), config (17), config/workflow, config/action,<br/>routing, routing/inventory, repository/* (24 subpkgs)"]
    L5["Layer 5–7: Workflow, Repository Facade & Domain Helpers<br/>workflow (10), repository (10), taskcreation, status,<br/>dbinit, templates (7), observability, validation"]
    L8["Layer 8: Core Services<br/>internal/services (fan-in 10, fan-out 32)"]
    L9["Layer 9–10: API, Gates & Runner<br/>api, api/viewer, gatepersist, runner (fan-out 16)"]
    L11["Layer 11–12: Wiring & Presentation Hosts<br/>cli (fan-out 23), viewer/server (fan-out 21),<br/>cmd/server, formatters"]
    L13["Layer 13–14: CLI Commands & Entry Point<br/>cli/commands (fan-out 35) → cmd/shark"]

    L0 --> L2
    L2 --> L5
    L5 --> L8
    L8 --> L9
    L9 --> L11
    L11 --> L13
```

### Key Internal Dependency Matrix

| Source Package | Target Package(s) | Type | Reason |
|---|---|---|---|
| `cmd/shark` | `internal/cli`, `internal/cli/commands` (blank import), `internal/repository/repoerr`, `internal/services` | Compile | CLI bootstrap, Cobra command registration side effects, DB/question error exit-code mapping |
| `cmd/server` | `internal/viewer/server`, `internal/config`, `internal/observability` | Compile | HTTP server startup, observability init, service container re-export |
| `internal/cli/commands` (fan-out 35) | `internal/cli`, `internal/services`, `internal/runner`, `internal/routing`, `internal/gatepersist`, `internal/viewer/server`, `internal/workflow`, `internal/models`, `internal/keys`, `internal/db`, `internal/fileops`, `internal/templates`, `internal/sharkdata`, `internal/config`, … | Compile | All 205 CLI handlers directly orchestrate services, runner, routing, viewer, and (in legacy helpers like `epic_helpers.go`) direct DB backups and file writes |
| `internal/cli` (fan-out 23) | `internal/services`, `internal/repository`, `internal/dbinit`, `internal/workflow`, `internal/config`, `internal/observability`, `internal/templates` | Compile | Global singleton containers (`db_global`, `services_global`, `workflow_global`, `observability_global`) and `Get*Service()` factory accessors |
| `internal/viewer/server` (fan-out 21) | `internal/api`, `internal/api/viewer`, `internal/viewer`, `internal/services`, `internal/repository`, `internal/dbinit`, `internal/workflow`, `internal/config`, `internal/observability` | Compile | Constructs full `ServiceContainer`, mounts all REST + viewer routes, serves embedded `viewer.html` |
| `internal/runner` (fan-out 16) | `internal/routing`, `internal/gatepersist`, `internal/gateresult`, `internal/gaterun`, `internal/attemptjournal`, `internal/inlineattest`, `internal/workercontrol`, `internal/services`, `internal/workflow`, `internal/config/action`, `internal/gitutil`, `internal/models` | Compile | Autonomous stage execution, multi-harness Gate B checks, attempt journaling, Ed25519 receipts, gate ingestion |
| `internal/gatepersist` (fan-out 6) | `internal/gateresult`, `internal/gaterun`, `internal/models`, `internal/repository/repoerr`, `internal/services`, `internal/workflow` | Compile | Transactional persistence of `GateResult` findings, kickbacks, and guarded transitions |
| `internal/services` (fan-out 32) | `internal/models`, `internal/workflow`, `internal/repository` (and select subpkgs), `internal/config`, `internal/templates`, `internal/taskcreation`, `internal/status`, `internal/progress`, `internal/keys`, `internal/slug`, `internal/entitytype`, `internal/fileops`, `internal/research`, `internal/sharkdata`, `internal/gateresult`, `internal/attemptjournal`, `internal/inlineattest` | Compile | Core domain logic, polymorphic transitions, sprints, viewer projections, prompt rendering, disposition attestation |
| `internal/repository` (fan-out 22) | All 25 `internal/repository/*` subpackages (`task`, `epic`, `feature`, `sprint`, `question`, `bug`, `changecard`, `techdebt`, `idea`, `note`, `entityhistory`, `entityrel`, `entitydoc`, `claim`, `worksession`, `tag`, `search`, `portfolio`, `planhierarchy`, `advanceguard`, `dbconn`, `repoerr`, `repoutil`) | Compile | Root facade re-exporting types and constructors via `aliases.go` |
| `internal/taskcreation` (fan-out 8) | `internal/repository`, `internal/models`, `internal/config`, `internal/fileops`, `internal/keys`, `internal/slug`, `internal/templates`, `internal/workflow` | Compile | Transactional task creation, key generation, markdown authoring *(couples to concrete `*repository.*` structs)* |
| `internal/config` (fan-out 6) | `internal/config/workflow`, `internal/config/action`, `internal/config/template`, `internal/config/validation`, `internal/entitytype`, `internal/sharkdata` | Compile | Unified `.sharkconfig.json` and workflow/action/template config loading |
| `internal/dbinit` (fan-out 4) | `internal/db`, `internal/repository`, `internal/projectroot`, `internal/config` | Compile | Cloud-aware SQLite/Turso initialization and daily local backup rotation |
| `internal/db` (fan-out 2) | `internal/searchindex`, `internal/slug` | Compile | Schema v36 creation, FTS5 table SQL, and slug backfill migration |
| `internal/models` (fan-in 44, fan-out 0) | *(none — stdlib only)* | Compile | Pure domain structs shared across every layer above |
| `internal/sharkdata` (fan-in 5, fan-out 0) | *(none — stdlib + `yaml.v3`)* | Compile | Embedded canonical `default_data/` tree; zero internal dependencies prevents cycles with `config`/`templates` (at the cost of duplicating some validator constants) |

### Architectural Coupling Hotspots
- **Highest Fan-In (Stability Anchors):** `internal/models` (44), `internal/repository/dbconn` (23), `internal/config` (17), `internal/repository/repoerr` (15), `internal/keys` (11), `internal/repository` (10), `internal/services` (10), `internal/workflow` (10).
- **Highest Fan-Out (Coupling Hubs):** `internal/cli/commands` (35), `internal/services` (32), `internal/cli` (23), `internal/repository` (22), `internal/viewer/server` (21), `internal/runner` (16).
- **Boundary Leakage:** `internal/services/sprint_service.go:3337` and `internal/taskcreation/creator.go:26` depend on concrete `*repository.DB` / `*repository.*Repository` instead of interfaces; `internal/cli/commands/epic_helpers.go` imports `internal/db` and `internal/fileops` directly, bypassing the service layer.

---

## 2. External Dependencies

`go.mod` pins **22 direct modules** and **100 indirect modules** (122 total external modules, 639 edges in `go mod graph`). Version freshness was checked live via `go list -m -u -json all`.

### Direct Go Dependencies (`go.mod`)

| Module | Current Version (`go.mod`) | Latest Available | License | Transitive Tree | Purpose | Health Status |
|---|---|---|---|---:|---|---|
| `github.com/spf13/cobra` | `v1.10.2` | `v1.10.2` (up-to-date) | Apache-2.0 | 6 | CLI command tree & flags | Actively maintained |
| `github.com/spf13/viper` | `v1.21.0` | `v1.21.0` (up-to-date) | MIT | 33 | Flag/env configuration binding | Actively maintained |
| `github.com/google/uuid` | `v1.6.0` | `v1.6.0` (up-to-date) | BSD-3-Clause | 0 | Run/session/attempt UUID generation | Actively maintained |
| `gopkg.in/yaml.v3` | `v3.0.1` | `v3.0.1` (up-to-date) | MIT / Apache-2.0 | 0 | Workflow, routing, and manifest YAML parsing | Maintenance-only (archived upstream; stable; `go.yaml.in/yaml/v3` already present indirectly) |
| `github.com/pterm/pterm` | `v0.12.82` | `v0.12.85` | MIT | **99** | Terminal tables, colors, progress bars | Behind by 3 patches; **heaviest transitive tree (99 modules)** |
| `github.com/mattn/go-runewidth` | `v0.0.16` | `v0.0.33` | MIT | 1 | Unicode console width alignment | Outdated (17 minor/patch releases behind) |
| `github.com/stretchr/testify` | `v1.11.1` | `v1.12.1` | MIT | 5 | Test assertions & mocks (test-only usage) | Slightly behind (1 minor) |
| `modernc.org/sqlite` | `v1.47.0` | `v1.64.0` | BSD-3-Clause | 39 | Pure-Go SQLite database driver | **17 minor releases behind** (active SQLite engine/bugfix cadence) |
| `github.com/tursodatabase/libsql-client-go` | `v0.0.0-20251219100830-236aa1ff8acc` | `v0.0.0-20260528064733-9d5d30a29a60` | MIT | 5 | Turso/libSQL cloud database driver | Unversioned pseudo-version (~5 months behind latest commit) |
| `go.opentelemetry.io/otel` (+ `sdk`, `sdk/metric`, `metric`, `trace`, `stdouttrace`, `stdoutmetric`, `otlptracegrpc`, `otlpmetricgrpc` — 9 modules) | `v1.42.0` | `v1.48.0` | Apache-2.0 | **91** | Distributed tracing, metrics & OTLP gRPC export | **6 minor releases behind**; heavy gRPC/protobuf transitive tree (91 modules) |
| `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` | `v0.67.0` | `v0.73.0` | Apache-2.0 | 30 | HTTP server auto-instrumentation middleware | **6 minor releases behind** (paired with `otel`) |
| `golang.org/x/sys` | `v0.42.0` | `v0.51.0` | BSD-3-Clause | 0 | Low-level Unix/Windows syscalls (`flock`, `renameat2`, `O_NOFOLLOW`) | Behind (9 monthly releases) |
| `golang.org/x/term` | `v0.40.0` | `v0.49.0` | BSD-3-Clause | 1 | Terminal TTY detection & width | Behind (9 monthly releases) |
| `golang.org/x/text` | `v0.34.0` | `v0.45.0` | BSD-3-Clause | 0 | Unicode NFD normalization in `internal/slug` | Behind (11 monthly releases) |

### Deprecated Transitive Dependencies

| Module | Current Version | Kind | Deprecation Notice (`go list -m -json`) |
|---|---|---|---|
| `github.com/GoogleCloudPlatform/opentelemetry-operations-go/detectors/gcp` | `v1.30.0` | Indirect | Deprecated: use `go.opentelemetry.io/contrib/detectors/gcp` instead |
| `github.com/golang/protobuf` | `v1.5.4` | Indirect | Deprecated: use `google.golang.org/protobuf` instead |

### External Frontend CDN Dependencies (`internal/viewer/assets/viewer.html`)

| Library | URL (`viewer.html:6-8`) | Version Pinning | SRI Hash | Risk |
|---|---|---|---|---|
| `marked` | `https://cdn.jsdelivr.net/npm/marked/marked.min.js` | **Unpinned (`@latest`)** | Missing | High — floating remote JS executed in viewer origin with unsanitized `innerHTML` |
| `mermaid` | `https://cdn.jsdelivr.net/npm/mermaid@10/dist/mermaid.min.js` | Major-only (`@10`) | Missing | Medium — mutable minor/patch CDN asset without integrity check |
| `svg-pan-zoom` | `https://cdn.jsdelivr.net/npm/svg-pan-zoom@3.6.2/dist/svg-pan-zoom.min.js` | Exact (`3.6.2`) | Missing | Medium — remote script without SRI hash; breaks in air-gapped environments |

### External Runtime CLI Integrations

| External Tool | Invocation Site | Purpose |
|---|---|---|
| `git` | `internal/gitutil/command_*.go`, `internal/runner/worktree.go`, `rework_candidate_git.go` | Worktree isolation, repo root detection, checkout digesting |
| `claude` | `internal/runner/claude_dispatcher.go` | Anthropic Claude Code CLI agent execution (`-p`, `--output-format json`) |
| `codex` | `internal/runner/codex_dispatcher.go`, `internal/routing/inventory/prober.go` | OpenAI Codex CLI execution (`codex exec --json`) and `app-server --stdio` model catalog probing |
| `copilot` | `internal/runner/copilot_dispatcher.go` | GitHub Copilot CLI execution (`--output-format json --stream off`) |
| `xdg-open` / `open` / `cmd` | `internal/cli/commands/web.go:77-81` | Launches default OS browser for `shark web` |

---

## Related Documents

- [System Overview](system-overview.md)
- [Package Dependency Graph](../diagrams/structural/package-dependencies.md)
- [Outdated Components](../technical-debt/outdated-components.md)
- [Dependency Analysis](../analysis/dependency-analysis.md)
