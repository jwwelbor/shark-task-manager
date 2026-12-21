# Error Handling, Validation & Logging Patterns

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:50:00-06:00

## 1. Error Hierarchy Across Layers

Shark uses Go idiomatic sentinel errors (`errors.New`) and typed error structs matched via `errors.Is` / `errors.As`, organized into four distinct layers:

### Layer 1: Repository Errors (`internal/repository/repoerr/errors.go`)
- `ErrNotFound` (`IsNotFound` matches both `ErrNotFound` and `sql.ErrNoRows`)
- `ErrDatabaseFailure` (`IsDatabaseFailure` maps to CLI **exit code 2** in `cmd/shark/main.go:36-38`)
- `ErrConditionalWriteConflict` (CAS mismatch; mapped to `QuestionRuleConflict` in `question_service.go:110`)
- `ErrAmbiguousKey`
- `IsSQLiteUniqueViolation(err)` (normalizes `"UNIQUE constraint failed"` across `modernc/sqlite` and `libsql`)
- *Uneven adoption gap:* Newer repos (`bug`, `changecard`, `techdebt`, `sprint`, `idea`, `question`) wrap `repoerr`; older repos (`epic`, `feature`, `task`, `document`, `note`, `worksession`) often return raw `sql.ErrNoRows` or plain `fmt.Errorf`.

### Layer 2: Domain, Config & Template Errors
- **Workflow Config (`internal/config/workflow/`):** `WorkflowValidationError` (carries `Message` + `Fix`), `NoCandidateError`, `AmbiguousSelectionError`, `CoreOutcomeError`, `ResultContractError`, `ErrDeprecatedWorkflowConfigJSON`.
- **Action Config (`internal/config/action/`):** `OrchestratorValidationError`, `StatusNotFoundError`.
- **Templates (`internal/templates/agent_body.go:18-31`):** `UnrenderedTokenError` (maps to CLI **exit code 3** in `next.go:420`).
- **Runner / Gate (`internal/runner/`, `internal/gaterun/`):** `ErrAgentOutputTooLarge` (>256 KiB stdout/stderr), `PreCommitVerificationError` (triggers `PauseReasonUncertainMutation`), `gaterun.ConflictError`.

### Layer 3: Service Errors (`internal/services/`)
- **Transition & Guards (`transition_types.go:16-68`, `entity_disposition_guard.go`, `parking_exit.go`, `parking_resume.go`):**
  - `ErrReasonRequired`, `ErrForceReasonRequired`, `BackwardReasonError` (`Is(ErrReasonRequired)`), `dispositionManualReasonError` (`Is(ErrDispositionMismatch) || Is(ErrReasonRequired)`).
  - `ErrForceTerminalReopenSourceNotTerminal`, `ErrAdvanceGuardSessionRequired`, `ErrAdvanceGuardFromStatusRequired`, `ErrAdvanceGuardRepeatRejected`, `ErrAdvanceGuardStaleFromStatus`, `ErrAdvanceGuardForceRepeatNotAllowed`, `ErrAdvanceGuardForceRepeatReasonRequired`.
  - `ErrReviewReworkRouteMissing`, `ErrReviewReworkTargetMismatch`, `ErrReviewReworkForceNotAllowed`, `ErrReviewReworkLeaseUnauthorized`, `ErrReviewReworkQuestionBlocked`, `ErrDispositionMismatch`.
  - `TransitionRejectedError` (with user-actionable `ClientMessage`), `ResearchTransitionError`, `ErrParkingExitNotAllowed`, `ErrParkingResumeUnresolved`, `ErrResumeReasonRequired`, `ErrReservedNoteMetadata`.
- **Question Errors (`question_service.go:60-114`, `question_blocker.go:44`):** `QuestionRuleError` (`QuestionRuleValidation` → HTTP 400; `QuestionRuleConflict` → HTTP 409), `QuestionFullReadDeniedError` (HTTP 403), `QuestionOwnerMismatchError`, `QuestionTransitionPolicyError`, `QuestionBlockedError` (carries `CandidateType`, `CandidateKey`, `*QuestionBlock`).
- **Tag, Size & Viewer Errors (`tag_errors.go`, `size_enforcement.go`, `viewer_service.go:39-57`):** `ValidationError`, `NotFoundError`, `ConflictError`, `TagInUseError`, `UnregisteredTagError`, `TagRequiredError`, `SizeRequiredError`, `SecurityError` (HTTP 403), `FileTooLargeError` (HTTP 413).

### Layer 4: Presentation & CLI Exit Codes (`cmd/shark/main.go`, `internal/cli/cli_error.go`, `internal/api/common.go`)

| Exit Code / HTTP Status | Meaning | Mapping Source |
|---|---|---|
| CLI `0` | Success | `cmd/shark/main.go` |
| CLI `1` | General command error, entity not found, validation error | `extractExitCode(err, 1)` + direct `os.Exit(1)` in legacy commands |
| CLI `2` | Database or system failure | `repoerr.IsDatabaseFailure(err)` (`main.go:36-38`) or `"exit code 2: "` prefix |
| CLI `3` | Business-rule / workflow conflict / unrendered prompt token / cancelled confirmation | `"exit code 3: "` prefix or direct `os.Exit(3)` (`next.go:419`, `status_group.go:255`) |
| CLI `4` | `--field` expression not found in JSON output | `*cli.FieldNotFoundError` (`main.go:69-80`) |
| HTTP `400` / `403` / `404` / `409` / `413` / `422` / `500` / `503` | Validation / Security or Actor Denial / Not Found / Conflict or Dep Hold / Body >2 MiB / Invalid Transition / Internal / DB Down | `internal/api/common.go`, `question_handler.go`, `api/viewer/handler.go`, `api/transitionerror/` |

---

## 2. Error Response Formats

- **CLI JSON Mode (`--json` / `SHARK_OUTPUT=json`):** Emitted to **`os.Stdout`** via `cli.ErrorJSON(CLIError{...})` (`internal/cli/cli_error.go`) so machine callers parse stdout uniformly:
  ```json
  {
    "error": true,
    "code": "QUESTION_BLOCKED",
    "message": "...",
    "entity": "task",
    "entity_key": "T-E07-F01-001",
    "question_block": { "..." }
  }
  ```
- **CLI Human Mode:** Printed to `os.Stderr` (`Error: <msg>`).
- **HTTP API (`internal/api/common.go:18-22`):**
  ```json
  {
    "error": "Conflict",
    "message": "human-readable detail",
    "details": ["optional field errors"]
  }
  ```

---

## 3. Recovery & Resilience Patterns

| Pattern | Implementation | Scope |
|---|---|---|
| **SQLite Write-Lock Contention** | `SQLiteImmediateDSN` sets `_txlock=immediate`, `_pragma=busy_timeout(5000)`, WAL mode (`internal/db/sqlite_dsn.go:15`) | Local SQLite concurrency |
| **Crash-Safe Attempt Reconciliation** | `reconcileInterruptedStageAttempts` (`internal/runner/attempt_reconcile.go`) retires interrupted attempts, classifies `EffectCertainty`, and refuses blind retry on `uncertain_mutation` | `shark run` crash recovery |
| **Bounded Retry & Fallback Chain** | `EvaluateRecoveryEligibility` (`internal/runner/recovery_eligibility.go`) retries `same_route_retries` with `backoff`, steps through `FallbackCandidates`, or hands off to Gate A inline reservation | `shark run` transient / executable failures |
| **Compensating Guard Rollback** | `compensateAdvanceGuard` deletes `advance_guard_consumptions` row if non-tx CAS update fails (`internal/services/entity_advance_guard.go`) | Non-tx guarded transitions |
| **Two-Phase Lease Retirement** | `gatepersist.Coordinator.Persist` releases claim only when `RetirementConfirmed && RunConcluded` after commit (`internal/gatepersist/coordinator.go`) | Prevents premature lease release on crash |
| **Subprocess Runaway Protection** | `Setpgid: true` + `SIGKILL` to `-pid` on context cancel or >256 KiB output overflow (`internal/runner/adapter_common.go`, `internal/gitutil/command_unix.go`) | Prevents zombie AI/git child processes (Unix only; Windows falls back to single-process kill) |
| **Graceful HTTP Shutdown** | `signal.NotifyContext` + 30s `srv.Shutdown` timeout (`internal/viewer/server/server.go:25,193`) | `cmd/server` & `shark web` |
| **Daily Automated Local Backups** | `ensureLocalBackup` copies `.db`/WAL/SHM daily into `.shark-backups/` keeping `backup_files` (default 7) (`internal/dbinit/backup.go`) | Local SQLite startup |

---

## 4. Input Validation Patterns

1. **Constructor Fail-Fast:** `requireNonNil(...)` panics on missing required service dependencies (`internal/services/helpers.go:12-16`).
2. **Strict Schema Decoding (Newer Surfaces):** `QuestionHandler`, `ViewerMutationHandler`, `routing.ParseDocument`, `workercontrol.Envelope`, and `gateresult.GateResult` enforce `DisallowUnknownFields()`, trailing-JSON rejection, duplicate-key rejection, and strict byte/collection bounds (256 KiB / 100 items / 2 MiB HTTP). *Legacy `/api/v1/{epics,features,tasks}` handlers do not yet enforce unknown-field or body-size limits.*
3. **Path Containment & Symlink Defense:** `EditService`, `ViewerService`, `attemptjournal`, `inlineattest`, `sharkdata`, and `runner` reject `..` traversal and verify symlink containment via `EvalSymlinks` / `O_NOFOLLOW` / `os.OpenRoot`. *Gap: `fileops.EntityFileWriter` lacks `ProjectRoot` containment checks.*

---

## 5. Logging & Telemetry Patterns (`internal/observability/`)

- **Structured Logging (`logger.go`):** Uses stdlib `log/slog` configured from `.sharkconfig.json` (`log_level`, `log_format`: `text`/`json`, `log_file`) and env overrides (`SHARK_LOG_*`). Defaults to `os.Stderr` (never `stdout`) so `--json` output stays uncorrupted.
- **Runner Liveness & Transcripts (`runner/logging.go`, `liveness.go`, `transcript.go`):** Emits `run.start`, `run.stage.start`, `run.stage.dispatch` (redacted, 1024-byte capped), `run.stage.complete`, `run.stage.transition`, `run.stage.error`, `run.stage.recovery`, `run.end`. `LivenessRecorder` uses open-append-write-close per event to `.shark/runs/<run_id>/run.log` so logs survive `SIGKILL`.
- **OpenTelemetry (`provider.go`, `metrics.go`, `file_jsonl_exporter.go`):** Emits `shark.cli.command.{duration,invocations,errors}` and `shark.db.query.{duration,errors}` via `otlp` (gRPC `WithInsecure()`), `stdout` (`stderr`), or `file_jsonl` (`shark-data/.stats/events.jsonl`).
- **Known Operational Defects:**
  - **No log rotation:** `logger.go:82-112` opens `./shark.log` append-only; with `"log_level": "debug"` in `.sharkconfig.json`, `./shark.log` grew to **145.9 MB (823,774 lines, 98.2% `run.stage.start` from runaway loops)**.
  - **Error-path telemetry drop:** `cmd/shark/main.go:110` invokes `cli.RootCmd.Execute()` directly instead of `cli.Execute()`, skipping `RecordCommandMetrics`, `ShutdownObservability()`, and `CloseDB()` whenever a CLI command returns an error.

---

## Related Documents

- [Business Logic](business-logic.md)
- [Workflows](workflows.md)
- [Security Vulnerabilities](../technical-debt/security-vulnerabilities.md)
- [Observability & Infrastructure](../specialized/infrastructure/environment-configuration.md)
