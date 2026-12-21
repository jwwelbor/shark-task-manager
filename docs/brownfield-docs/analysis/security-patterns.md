# Security Patterns Analysis

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:02:00-06:00

This document catalogs how security controls are currently implemented (or absent) across six architectural domains in Shark Task Manager. For severity-rated vulnerability findings and remediation steps, see [Security Vulnerabilities](../technical-debt/security-vulnerabilities.md).

---

## 1. Authentication Patterns

| Surface | Current Pattern | Evidence | Assessment |
|---|---|---|---|
| **HTTP API & Web Viewer** | **None.** No bearer token, session cookie, Basic Auth, or API key on any of the 40+ routes | `internal/viewer/server/server.go:103-147` | **Gap** — relies purely on loopback `127.0.0.1` binding (which does not stop browser CSRF or local cross-port access) |
| **Turso Cloud DB** | Bearer JWT passed via `?authToken=` query parameter on `libsql://` / `https://` DSN, loaded from `auth_token_file` or `TURSO_AUTH_TOKEN` | `internal/db/auth.go:11`, `internal/db/turso_driver.go` | **Adequate** — avoids hardcoding secrets in `.sharkconfig.json` via env expansion (`$SHARK_AUTH_TOKEN_FILE`) |
| **Inline Worker Attestation** | Parent-only **Ed25519** cryptographic signatures over canonical JSON receipts + single-use 32-byte `crypto/rand` launch tokens (SHA-256 hashed, `subtle.ConstantTimeCompare`) | `internal/inlineattest/attest.go`, `keys_unix.go`, `internal/runner/controller_inline_reserve.go`, `run_inline_launch.go` | **Strong** — enforces `0600` key perms and `O_NOFOLLOW` on Unix |

---

## 2. Authorization & Access-Control Patterns

| Control | Current Pattern | Evidence | Assessment |
|---|---|---|---|
| **HTTP Role/Actor Enforcement** | Only `GET /api/v1/questions/{key}/full` checks an unauthenticated `?actor=` param against `QuestionState.ResolutionOwner` / `Responders` (`403` on denial) | `internal/api/question_handler.go`, `internal/services/question_service.go` | Advisory only (client-supplied `?actor=`, no authentication) |
| **Work Lease Ownership** | `ClaimService` verifies `session_id` on `Release`, `RecordResponse`, `TransitionReviewReworkWithTx` (`VerifySessionWithTx`), and `advance_guard` | `internal/services/claim_service.go`, `entity_advance_guard.go`, `entity_disposition_guard.go` | **Strong** for multi-agent coordination safety |
| **Independent Review Separation** | `EvaluateReviewAdmission` enforces producer vs. reviewer lineage separation (fresh session, dimension separation, candidate digest binding) | `internal/runner/review_admission.go`, `review_lineage.go` | **Strong** governance control |
| **Browser Origin Isolation** | `WithLocalCORS` checks `localhost` / `127.0.0.1` (any port) on `/api/v1/viewer/*` and `/api/v1/edit/file` only, **without** blocking non-local non-`OPTIONS` requests | `internal/api/viewer/cors.go:53-75` | **Weak** — vulnerable to cross-origin `POST` CSRF and any-port localhost access |

---

## 3. Data Encryption (At Rest & In Transit)

| Channel / Store | Current Pattern | Evidence | Assessment |
|---|---|---|---|
| **Local SQLite (`shark-tasks.db`)** | Unencrypted local SQLite file (`modernc.org/sqlite`) + `.shark-backups/` | `internal/db/sqlite_driver.go`, `internal/dbinit/backup.go` | Acceptable for local dev tool (OS filesystem permissions) |
| **Turso Cloud Transport** | TLS via `libsql://` / `https://` | `internal/db/turso_driver.go` | **Strong** |
| **Local HTTP Server** | Plaintext HTTP on loopback (`127.0.0.1`) | `internal/viewer/server/server.go`, `cmd/server/main.go` | Acceptable for loopback, **unsafe** if bound externally (`StartServer` defaults empty `Addr` to `:8080`!) |
| **OTLP Telemetry Export** | Hardcoded plaintext gRPC (`WithInsecure()`) | `internal/observability/provider.go:187,225` | **Gap** when exporting to remote OTLP collectors |

---

## 4. Input Validation & Boundary Defense Patterns

| Boundary | Pattern Used | Evidence | Gaps |
|---|---|---|---|
| **SQL Persistence** | 100% parameterized `database/sql` queries; allowlisted table switches (`dbconn.ConditionalStatusUpdate`); FTS5 token quoting; `quoteIdent` in `cmd/dbdump` | `internal/repository/*`, `cmd/dbdump/main.go:108-114` | None found |
| **Subprocess Execution** | Explicit argv slices via `exec.CommandContext` (zero `sh -c`), NUL-byte rejection, `--` prefix guard, `Setpgid` + `SIGKILL -pid`, 256 KiB output cap, `-c core.fsmonitor=false` | `internal/runner/adapter_common.go`, `internal/gitutil/command_unix.go`, `internal/routing/inventory/prober.go` | Windows lacks process-group kill (`dispatcher_other.go`) |
| **Filesystem Traversal** | `isContained` + `filepath.EvalSymlinks` in `EditService` & `ViewerService`; `O_NOFOLLOW` + `0600` in `attemptjournal` & `inlineattest`; `os.OpenRoot` + TOCTOU `SameFile` in `rework_candidate.go` | `internal/services/edit_service.go`, `internal/attemptjournal/`, `internal/runner/rework_candidate*.go` | Missing `projectRoot` path allowlist/denylist on viewer read/write (`SEC-03`); missing containment check in `internal/fileops/writer.go` (`SEC-06`) |
| **JSON / YAML Parsing** | Strict `DisallowUnknownFields`, duplicate-key & trailing-JSON rejection, 256 KiB / 2 MiB caps on `QuestionHandler`, `ViewerMutationHandler`, `routing`, `workercontrol`, `gateresult` | `internal/api/question_handler.go`, `internal/routing/document.go`, `internal/workercontrol/envelope.go` | Legacy `/api/v1/{epics,features,tasks}` lack unknown-field & body-size limits |
| **HTML Rendering (Web SPA)** | `mermaid` sets `securityLevel: 'strict'`; `escapeHtml` used in metadata tables | `internal/viewer/assets/viewer.html:5556,6565` | **`marked.parse(...)` directly into `mdDiv.innerHTML` with zero sanitization (`SEC-01`)** |

---

## 5. Logging & Audit-Trail Patterns

- **Business Audit Trail:** Immutable status transition history in `entity_history` (plus legacy `task_history`), rejection notes and `disposition_guard`/`gate_summary` notes in `entity_notes`, replay ledger in `advance_guard_consumptions`, admission overrides in `sprint_admission_overrides`, and 7-state `AttemptRecord` JSON journals under `.shark/runs/`.
- **Redaction Controls:** `routing/redact.go` and `runner/redact.go` scrub `-p` prompt arguments, bearer tokens, auth headers, URL userinfo, `sk-`/`gh*`/`xox*`/`AKIA`/`eyJ` tokens, and secret KV pairs from logs, `RunResult`, `AttemptRecord`, and transcripts. `workercontrol` and `gateresult` reject envelopes containing credentials or prompt leaks.
- **Operational Gaps:** No log rotation on `./shark.log` (145.9 MB) or `events.jsonl`; `cmd/shark/main.go` bypasses `cli.Execute()` error-path OTel shutdown.

---

## 6. Secrets Management Approach

- **Configuration:** `.sharkconfig.json` references `$SHARK_AUTH_TOKEN_FILE` and `$SHARK_DB_URL` via `os.ExpandEnv` rather than embedding raw tokens; no hardcoded secrets were found in production Go files.
- **Worker Env Isolation (`internal/runner/adapter_common.go`):** Always strips `SHARK_INLINE_ATTESTATION_KEY*` from worker subprocess environments; `IsolateEnv` / `ApprovedEnvRefs` mode forwards only explicitly allowlisted env vars and blocks attestation key forwarding (`policy_denial`).
- **Key Storage:** Inline attestation private keys are loaded with `O_NOFOLLOW`, `IsRegular()`, and strict `0600` mode verification (`internal/inlineattest/keys_unix.go`); `.shark/harness-inventory.json` and `.prompt` files are written atomically with `0600` permissions.

---

## Related Documents

- [Security Vulnerabilities](../technical-debt/security-vulnerabilities.md)
- [Error Handling & Logging](../behavior/error-handling.md)
- [Remediation Plan](../technical-debt/remediation-plan.md)
