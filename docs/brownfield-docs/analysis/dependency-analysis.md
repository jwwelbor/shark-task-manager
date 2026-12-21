# Dependency Analysis

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:02:00-06:00

## 1. Dependency Inventory Summary

| Metric | Value | Source |
|---|---:|---|
| Internal Go packages (`go list ./...`) | **93** | `go list -json ./...` |
| Internal compile-time circular dependencies | **0** | Enforced by Go compiler (15-layer DAG) |
| Direct external Go modules (`go.mod`) | **22** | `go.mod` |
| Indirect external Go modules (`go.mod`) | **100** | `go list -m -json all` |
| Total external Go modules | **122** | `go list -m all` |
| Total `go mod graph` edges | **639** | `go mod graph` |
| Deprecated modules (direct / indirect) | **0 / 2** | `go list -m -u -json all` |
| External frontend CDN scripts | **3** | `internal/viewer/assets/viewer.html:6-8` |

---

## 2. Dependency Freshness Breakdown (22 Direct Go Modules)

| Freshness Band | Count | Modules |
|---|---:|---|
| **Up-to-date** | 4 | `cobra v1.10.2`, `viper v1.21.0`, `uuid v1.6.0`, `gopkg.in/yaml.v3 v3.0.1` *(archived upstream)* |
| **1–3 minor/patch behind** | 2 | `pterm v0.12.82 → v0.12.85`, `testify v1.11.1 → v1.12.1` |
| **5–11 minor/monthly behind** | 14 | 9 × `go.opentelemetry.io/otel*` (`v1.42.0 → v1.48.0`), `otelhttp` (`v0.67.0 → v0.73.0`), `libsql-client-go` (~5m behind), `golang.org/x/{sys,term,text}` (9–11 releases) |
| **15+ minor releases behind** | 2 | `modernc.org/sqlite` (`v1.47.0 → v1.64.0`), `mattn/go-runewidth` (`v0.0.16 → v0.0.33`) |

---

## 3. Heavy Transitive Dependency Trees

Measured via BFS over `go mod graph`:

| Direct Module | Transitive Subtree Size | Primary Weight Drivers | Modernization Assessment |
|---|---:|---|---|
| `github.com/pterm/pterm@v0.12.82` | **99 modules** | `atomicgo.dev/keyboard` (50), `lithammer/fuzzysearch` (31), `gookit/color` (7) | **Disproportionately heavy** for CLI table & color rendering; strong candidate to replace with a minimal stdlib `tabwriter` + ANSI wrapper if shrinking binary size/supply-chain footprint |
| `go.opentelemetry.io/otel/exporters/otlp/*@v1.42.0` | **91 modules** | `google.golang.org/grpc` (47), `grpc-gateway/v2` (26), `envoyproxy/go-control-plane`, `golang/protobuf` (deprecated) | Major contributor to Shark's **44 MB** compiled binary size; consider OTLP/HTTP (`otlphttp`) if gRPC is not strictly required |
| `modernc.org/sqlite@v1.47.0` | **39 modules** | `modernc.org/libc` (27), `modernc.org/memory` (5) | Justified — delivers zero-CGO pure-Go SQLite with FTS5 |
| `github.com/spf13/viper@v1.21.0` | **33 modules** | `fsnotify`, `afero`, `mapstructure/v2`, `pelletier/go-toml/v2`, `go.yaml.in/yaml/v3` | Used lightly in `internal/cli/root.go` (4 `PM_*` env bindings); `.sharkconfig.json` is parsed directly via `encoding/json` in `internal/config/manager.go` — Viper is largely redundant! |
| `go.opentelemetry.io/contrib/.../otelhttp@v0.67.0` | **30 modules** | OTel SDK + `felixge/httpsnoop` | Justified for HTTP instrumentation |
| `github.com/tursodatabase/libsql-client-go` | **5 modules** | `coder/websocket`, `antlr4-go` | Lean cloud SQLite adapter |

> **Notable Finding — Near-Unused Heavy Dependency (`spf13/viper`):** `internal/config/manager.go` reads `.sharkconfig.json` directly with `encoding/json`, while `spf13/viper` (33 transitive modules) is used almost exclusively in `internal/cli/root.go` for 4 `PM_*` env-var bindings (`json`, `no-color`, `verbose`, `db`). Replacing those 4 bindings with `os.Getenv("PM_*")` would drop 33 transitive modules cleanly.

---

## 4. Internal Architectural Dependency Health

- **Acyclic Graph:** `0` compile-time circular dependencies across 93 packages.
- **Workarounds for Potential Cycles:** To prevent import cycles, several packages currently duplicate constants (`sharkdata/embed.go` copies `includeRegexp` and `expectedWorkflowFiles`; `workercontrol` copies `gateresult` byte bounds and secret regexes; `gaterun` was cleanly extracted to break cycles between `runner` and `gatepersist`). Extracting tiny shared contract packages (`internal/contracts` or `internal/workflowschema`) would eliminate the remaining copy-paste workarounds.
- **High Fan-In Stability:** `internal/models` (44), `internal/repository/dbconn` (23), `internal/config` (17), and `internal/repository/repoerr` (15) are well-positioned as low fan-out stability anchors (`fan-out = 0` for `models`, `dbconn`, `repoerr`).
- **High Fan-Out Bottlenecks:** `internal/cli/commands` (35), `internal/services` (32), `internal/cli` (23), and `internal/viewer/server` (21) act as top-level composition/wiring hubs.

---

## Related Documents

- [Dependencies](../architecture/dependencies.md)
- [Outdated Components](../technical-debt/outdated-components.md)
- [Package Dependency Graph](../diagrams/structural/package-dependencies.md)
