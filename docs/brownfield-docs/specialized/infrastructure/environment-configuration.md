# Environment Configuration & Observability

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:08:00-06:00

## 1. Configuration File Schema (`.sharkconfig.json`)

Parsed by `internal/config/manager.go` (`internal/config/config.go`), preserving unknown keys in `Config.RawData` and writing atomically via temp file + rename.

| Section / Key | Type | Default / Observed Value | Purpose |
|---|---|---|---|
| `database.backend` | string | `"sqlite"` (repo uses `"$SHARK_DB_BACKEND"`) | `"sqlite"` / `"local"` or `"turso"` (`os.ExpandEnv` applied) |
| `database.url` | string | `"./shark-tasks.db"` (repo uses `"$SHARK_DB_URL"`) | Local file path or `libsql://` / `https://` Turso URL |
| `database.auth_token_file` | string | `""` (repo uses `"$SHARK_AUTH_TOKEN_FILE"`) | Path to Turso JWT file or direct `eyJ...` token |
| `database.skip_migrations` | bool | `false` (repo sets `true`) | Turso-only fast-path flag skipping full DDL replay when `version >= 36` |
| `database.embedded_replica` | bool | `false` | *Parsed but unimplemented dead config* |
| `workflow_config` | string | `"shark-data/workflow/"` | Directory of per-entity YAML workflows or master index file |
| `shark_data_path` | string | `"shark-data"` | Local content bundle root (supports `~/` and absolute paths; rejects relative escapes) |
| `routing_config` / `routing_profile` | string | — | Multi-harness routing YAML path and active profile name |
| `inline_attestation_key_path` / `inline_attestation_public_key` | string | — | Parent-only Ed25519 signing/verification key config |
| `claim_ttl_seconds` | int | `900` (15m) | Entity work-lease TTL before automatic reclamation |
| `advance_guard.{enabled,mode,allow_repeat_with_force}` | object | — | Enables `advance_guard_consumptions` replay protection |
| `require_rejection_reason` | bool | `true` (repo) | Requires `--reason` on backward status transitions |
| `size_required_for` / `tag_required_for` | `[]string` | repo: all 7 work types / `["epic"]` | Enforces story-point sizing and managed tag presence |
| `max_parallel_items` / `sequential_dispatch` | int / bool | — | Caps or disables `parallel_candidates` in `shark next` / `plan` |
| `backups` / `backup_files` | bool / int | `true` / `7` | Daily local SQLite `.shark-backups/` snapshot retention |
| `web.{port,browsable_folders}` | object | `7777–7790` scan | Fixed port override and viewer sidebar folder list |
| `color_enabled`, `json_output`, `interactive_mode`, `console_width`, `viewer` | scalar | repo: color on, width 95 | CLI rendering preferences |
| `observability.*` | object | see Section 3 | OTel tracing, metrics, exporter, slog level/format/file, transcript capture |

---

## 2. Environment Variable Matrix

| Variable(s) | Reader Location | Purpose |
|---|---|---|
| `SHARK_DB_BACKEND`, `SHARK_DB_URL`, `SHARK_AUTH_TOKEN_FILE` | Expanded via `os.ExpandEnv` in `.sharkconfig.json` (`internal/dbinit/init.go`, `internal/cli/db_helper.go`) | Environment-driven database backend switching |
| `TURSO_AUTH_TOKEN` | `internal/db/auth.go:11` | Fallback Turso JWT auth token |
| `SHARK_OUTPUT=json` | `internal/cli/root.go:392-398` | Forces JSON output mode without passing `--json` |
| `PM_JSON`, `PM_NO-COLOR`, `PM_VERBOSE`, `PM_DB` | `internal/cli/root.go:361-375` (Viper `PM_` prefix) | Legacy CLI persistent flag overrides |
| `SHARK_CLAIM_TTL_SECONDS` | `internal/services/claim_service.go` | Overrides default 15-minute claim lease TTL |
| `SHARK_HARNESS`, `SHARK_HARNESS_VERSION`, `SHARK_HARNESS_MODEL` | `internal/services/harness_service.go` | Fallback AI harness identity injected into templates and claims |
| `SHARK_INLINE_ATTESTATION_KEY_FILE` (+ `SHARK_INLINE_ATTESTATION_KEY*`) | `internal/config/config.go:464`, stripped in `internal/runner/adapter_common.go` | Parent Ed25519 key path (strictly stripped from child worker envs) |
| `SHARK_OTEL_ENABLED`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_PROTOCOL`, `OTEL_SERVICE_NAME`, `SHARK_LOG_LEVEL`, `SHARK_LOG_FORMAT`, `SHARK_LOG_FILE` | `internal/observability/` (`ApplyEnvOverrides`) | Runtime observability & logging overrides |
| `PORT` | `cmd/server/main.go:17` | Loopback listen port for `cmd/server` (`127.0.0.1:$PORT`, default `8080`) |
| `CODEX_HOME` | `internal/runner/codex_dispatcher.go` | Session JSONL correlation directory for Codex CLI |

---

## 3. Monitoring, Tracing & Logging (`internal/observability/`)

- **Tracing & Metrics (`provider.go`, `metrics.go`, `file_jsonl_exporter.go`):**
  - Controlled by `observability.enabled`, `tracing_enabled`, `metrics_enabled`. Disabled config returns `NoopProvider()`.
  - **Exporters:** `stdout` (writes to `os.Stderr`), `otlp` (gRPC `WithInsecure()`, default `localhost:4317`), `file_jsonl` (traces only → `<projectRoot>/shark-data/.stats/events.jsonl`).
  - **Metrics Instruments:** `shark.cli.command.{duration,invocations,errors}`, `shark.db.query.{duration,errors}`, plus `otelhttp` server request spans.
- **Structured Logging (`logger.go`):**
  - Uses `log/slog` (`text` or `json` format) writing to `os.Stderr` or `observability.log_file` (`os.O_APPEND|os.O_CREATE|os.O_WRONLY`, **no rotation**).
  - *Observed repository state:* `.sharkconfig.json` sets `"log_level": "debug"` and `"log_file": "./shark.log"`, causing `./shark.log` to grow to **145.9 MB** (823,774 lines; 98.2% `msg=run.stage.start`), alongside 136 OTLP export errors (`Unavailable`/`Unauthenticated`).
- **Runner Liveness (`internal/runner/liveness.go`):**
  - Unconditionally writes per-run `.shark/runs/<run_id>/run.log` (independent of `observability.enabled`, preserving contract `X-08`) with open-append-write-close per event and 10s heartbeat ticks.

---

## Related Documents

- [Environment Topology Diagram](../../diagrams/architecture/environment-topology.md)
- [CI/CD Pipeline](cicd-pipeline.md)
- [Error Handling & Logging](../../behavior/error-handling.md)
