# Outdated Components & Dependency Freshness

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:58:00-06:00

All versions below were extracted directly from `go.mod` and `internal/viewer/assets/viewer.html`, and compared live against upstream module registries via `go list -m -u -json all` on `2026-12-20`.

---

## 1. Outdated Direct Go Dependencies (`go.mod`)

| Dependency | Current (`go.mod`) | Latest Available | Gap / EOL Status | Migration Path | Effort | Risk of Staying |
|---|---|---|---|---|---|---|
| `modernc.org/sqlite` | `v1.47.0` | `v1.64.0` | **17 minor releases behind** (active) | Drop-in `go get modernc.org/sqlite@latest` + full DB/FTS5 regression suite | Small | Medium — misses upstream SQLite engine bugfixes, FTS5/WAL patches, and libc updates (`modernc.org/libc v1.70.0`) |
| `go.opentelemetry.io/otel` (+ 8 sub-modules) | `v1.42.0` | `v1.48.0` | **6 minor releases behind** (active) | Coordinated minor bump across all 9 `otel` modules + `otelhttp` | Small | Medium — misses OTLP gRPC/exporter fixes and keeps deprecated transitive `detectors/gcp` pinned |
| `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` | `v0.67.0` | `v0.73.0` | **6 minor releases behind** (pre-1.0) | Upgrade alongside `go.opentelemetry.io/otel v1.48.0` | Small | Medium — pre-1.0 minor versions may require minor option updates |
| `github.com/tursodatabase/libsql-client-go` | `v0.0.0-20251219100830-236aa1ff8acc` | `v0.0.0-20260528064733-9d5d30a29a60` | **Unversioned pseudo-version (~5 months old)** | Update pseudo-version and verify Turso integration tests | Small–Medium | Medium — protocol/WebSocket stability (`coder/websocket v1.8.12→v1.8.17`) and error-string changes |
| `github.com/mattn/go-runewidth` | `v0.0.16` | `v0.0.33` | **17 releases behind** (active) | Drop-in `go get` | Small | Low — Unicode width calculation drift for newer emoji/CJK tables |
| `golang.org/x/sys`, `x/term`, `x/text` | `v0.42.0` / `v0.40.0` / `v0.34.0` | `v0.51.0` / `v0.49.0` / `v0.45.0` | **9–11 monthly releases behind** | Drop-in `go get` | Small | Low–Medium — syscall wrappers (`flock`, `renameat2`) and Unicode tables |
| `github.com/pterm/pterm` | `v0.12.82` | `v0.12.85` | 3 patches behind (active; **99 transitive deps**) | Patch bump — or long-term evaluate lighter CLI table library | Small (bump) / Medium (replace) | Low (security), Medium (binary size & 99-module supply-chain footprint) |
| `github.com/stretchr/testify` | `v1.11.1` | `v1.12.1` | 1 minor behind (test-only) | Drop-in `go get` | Small | Low |
| `gopkg.in/yaml.v3` | `v3.0.1` | `v3.0.1` (final) | **Archived / maintenance-only upstream** | Migrate imports to `go.yaml.in/yaml/v3` (already in `go.mod` indirectly at `v3.0.4`) | Small | Low now; Medium long-term if unpatched YAML parsing issues arise |

---

## 2. Deprecated Transitive Modules (`go list -m -json all`)

| Indirect Module | Version | Deprecation Message | Remediation |
|---|---|---|---|
| `github.com/GoogleCloudPlatform/opentelemetry-operations-go/detectors/gcp` | `v1.30.0` | *"Use `go.opentelemetry.io/contrib/detectors/gcp` instead."* | Upgrade `go.opentelemetry.io/otel` stack to `v1.48.0` and run `go mod tidy` |
| `github.com/golang/protobuf` | `v1.5.4` | *"Use the `google.golang.org/protobuf` module instead."* | Transitive via gRPC/OTLP; verify clearance after upgrading OTel & `google.golang.org/grpc` (`v1.79.2`) |

---

## 3. Outdated / Unpinned Frontend & Tooling Components

| Component | Current State | Evidence | Status / Effort | Risk |
|---|---|---|---|---|
| **Web Viewer CDN `marked`** | Unpinned `@latest` (`cdn.jsdelivr.net/npm/marked/marked.min.js`) | `internal/viewer/assets/viewer.html:6` | **Unpinned, no SRI** · Small effort to vendor locally | **High** — silent breaking changes or CDN supply-chain compromise directly in viewer origin |
| **Web Viewer CDN `mermaid`** | Major-pinned `mermaid@10` | `internal/viewer/assets/viewer.html:7` | **No minor pin / no SRI** · Small effort to vendor | Medium — breaks offline/air-gapped viewer and lacks integrity verification |
| **Web Viewer CDN `svg-pan-zoom`** | `3.6.2` via CDN | `internal/viewer/assets/viewer.html:8` | **No SRI** · Small effort to vendor | Medium — external runtime dependency for a local tool |
| **`codecov/codecov-action`** | `@v3` | `.github/workflows/ci.yml:45` | **Deprecated major** (v4/v5 current) · Small effort | Low — CI upload deprecation |
| **Go Toolchain (`go.mod`)** | `go 1.25.0` (local host running `go1.26.0`) | `go.mod:3` | Current / supported | Low |
| **Legacy `docs/architecture/` docs** | Last major edits Feb–Nov 2026, pre-E39/E41/E42 | `docs/architecture/` | **Stale** (confirmed by maintainer) | Medium — misleads contributors and AI agents reading outdated architecture docs |

---

## Related Documents

- [Dependencies](../architecture/dependencies.md)
- [Technical Debt Summary](summary.md)
- [Dependency Analysis](../analysis/dependency-analysis.md)
- [Remediation Plan](remediation-plan.md)
