# Modernization Test Specifications

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:05:00-06:00

## 1. Current Test Coverage Assessment

Shark starts modernization from an unusually strong testing baseline — **1,065 Go test files (333,951 LOC)** yielding a **2.14x test-to-production LOC ratio**, plus **103 E40 benchmark contract tests** (`tests/contracts`, `-tags=benchcontracts`, 19,273 LOC) and a Playwright scaffold (`playwright.config.js`).

### Observed Testing Strengths
- **Service & Workflow Unit Isolation:** `internal/services` (2.20x), `internal/config` (4.39x), `internal/templates` (4.03x), `internal/api/viewer` (2.61x), and `internal/runner` (2.14x) use narrow consumer-side mock interfaces for fast, DB-free unit testing.
- **Database Isolation Primitive:** `internal/test.NewIsolatedTestDB(t)` provides per-test isolated SQLite databases (replacing legacy shared `test.GetTestDB()`).
- **Contract & Cross-OS Verification:** `.github/workflows/ci.yml` executes `make test-bench`, Windows/macOS/Linux `internal/fileops` & `scripts/check_file_length.go` boundary tests, and 4-pass `golangci-lint` (including `funlen <= 50` and `gocyclo <= 10`).

### Current Coverage Gaps to Close Before/During Modernization
1. **Zero co-located unit tests** in `internal/repository/worksession` (615 LOC), `internal/searchindex` (205 LOC), `internal/repository/document` (145 LOC), `internal/progress` (101 LOC), `internal/config/validation` (28 LOC), and `internal/api/transitionerror` (26 LOC).
2. **Low direct test ratios** in `internal/repository/feature` (0.61x), `internal/routing` (0.73x), and `internal/config/action` (0.87x).
3. **Un-testable `os.Exit` CLI paths** (60+ direct calls in `internal/cli/commands/`).
4. **Zero automated browser XSS / CSRF / edit-file security regression tests** for `viewer.html` and HTTP mutation endpoints.
5. **Release pipeline serial test bottleneck** (`go test -v -p=1 ./...` in `.github/workflows/release.yml:39`) caused by remaining tests coupled to shared `test.GetTestDB()`.

---

## 2. Required Test Matrix by Component

| Component / Wave | Unit Tests (Mocked / Pure) | Integration Tests (Real SQLite / FS / HTTP) | End-to-End / Contract Tests |
|---|---|---|---|
| **Web Viewer & HTTP Security (Wave 0)** | `cors_test.go` (non-local `Origin` rejection, `Content-Type` enforcement, CSRF token verification); `edit_service_test.go` (`.git/`, `.env`, `*.db`, `.sharkconfig.json` denylist + symlink escape) | `httptest.Server` tests verifying `403` on cross-origin `POST` (`text/plain`), `413` on >2 MiB body across all `/api/v1/*`, `Content-Security-Policy` header on `GET /{$}` | Playwright E2E (`playwright.config.js`): render markdown containing `<img src=x onerror="window.__xss=1">` and assert `window.__xss === undefined` + offline rendering without external CDN access |
| **CLI Entrypoint & Observability (Wave 0–1)** | `cmd/shark/main_test.go` verifying `cli.Execute()` runs `ShutdownObservability` & `CloseDB` on error; `logger_test.go` verifying log rotation at max size | Subprocess CLI test checking exit codes `0/1/2/3/4` and clean `--json` stdout with `log_level: debug` | Cross-OS build & smoke check (`linux`, `darwin`, `windows`) |
| **Persistence & Schema v37+ (Wave 2)** | `searchindex` SQL generation tests; `repoerr` error wrapping tests across all 25 subpackages | Fresh-DB baseline creation vs. upgrade-from-v36 golden schema diff (`sqlite_master` equivalence); cascade-delete tests for **every** entity type (`epic`, `feature`, `task`, `bug`, `change`, `tech_debt`, `idea`, `question`) verifying zero orphan rows in `sprint_assignments`, `entity_relationships`, `entity_claims`, `work_sessions`, `entity_documents`, `entity_history`; `worksession` non-task & median-duration tests | Turso/libSQL smoke suite (`skip_migrations: true` and `false`) + `dbdump`/`dbrestore` round-trip integrity test |
| **Core Services (Wave 3)** | Mocked unit tests for split `Sprint*Service` and `Viewer*Service`; `TaskService` setter order permutations; custom non-default workflow status names (proving zero hardcoded `"completed"`/`"ready_for_review"`) | Transaction rollback tests for `AddEntityToSprint` shift failure, `CloseSprintWithCarryover` rollback (no orphan next sprint), concurrent `Claim(Force:true)`, and `TechDebtService.Create` DB failure (no orphan markdown file) | Full lifecycle test: `create -> claim -> next -> transition -> cascade reopen -> sprint close` |
| **Runner, Routing & Shark-Data (Wave 4)** | `sharkdata` per-validator unit tests; typed `HarnessDescriptor` YAML rejection tests; `routing` Gate A/B determinism tests | `internal/runner/integration_test` with fake CLI dispatchers testing crash reconciliation, `PreCommitVerifier` failure pause, and worktree cleanup | `make test-bench` (`-tags=benchcontracts`, all 103 contract test files must stay green) |
| **CLI & HTTP Parity (Wave 5–6)** | In-process Cobra command tests (zero `os.Exit` panics/exits); strict JSON unknown-field & trailing-JSON tests across all `/api/v1/*` handlers | `cmd/server` startup from non-repo CWD verifying `ProjectRoot` discovery and `file_jsonl` span flush | Playwright SPA regression suite covering hierarchy navigation, spec edit save, status transition, and sprint views |

---

## 3. Recommended Test Frameworks & Tooling

- **Go Unit & Integration:** Go stdlib `testing` + `github.com/stretchr/testify v1.12.1` + `net/http/httptest` + `internal/test.NewIsolatedTestDB(t)` (never `test.GetTestDB()` for new tests).
- **Concurrency & Race Detection:** `go test -race ./...` added as a nightly or PR CI check (especially critical for `atomic.Pointer`, `LivenessRecorder`, `ClaimService`, and SQLite WAL pool tests).
- **Security & Static Analysis:** `govulncheck ./...` (add to `.github/workflows/ci.yml`), `golangci-lint` (`.golangci.yml` + `.golangci-limits.yml`), `scripts/check_file_length.go`.
- **Web Viewer E2E:** Playwright (`playwright.config.js`, already present in repo root) targeting an ephemeral `shark web --port 0` / `httptest.Server` instance.

---

## 4. Test Data Requirements

- **Golden Schema Snapshots:** Preserve sanitized pre-v36 SQLite fixture DBs (e.g., v28, v35, v36) under `test-fixtures/` so every schema migration wave verifies lossless upgrade on real legacy layouts — **never** run migration tests against production `shark-tasks.db`.
- **Custom Workflow Fixtures:** Include a workflow YAML fixture with non-standard status names (e.g., `drafting -> active -> shipped -> retired`, no literal `"completed"` or `"ready_for_review"`) to catch hardcoded status leaks.
- **Adversarial Security Fixtures:** Markdown payloads containing `<script>`, `<img onerror>`, SVG XSS, path traversal (`../../etc/passwd`), symlinked files pointing outside `projectRoot`, and sensitive repo paths (`.git/hooks/pre-commit`, `.sharkconfig.json`).

---

## Related Documents

- [Component Migration Order](component-order.md)
- [Validation Criteria](validation-criteria.md)
- [Code Metrics](../analysis/code-metrics.md)
