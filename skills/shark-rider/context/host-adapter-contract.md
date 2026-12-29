# Host adapter contract (provider-neutral)

## Scope

This file defines the provider-neutral request/result fields exchanged between a host adapter and the parent loop (`verbs/run.md`). It has no embedded mirror outside `skills/shark-rider/`.

## Request fields (parent -> adapter)

Exact wire fields from `shark next <key> --json` (`internal/cli/commands/next.go`'s `NextResponse`):

| Field | Meaning |
|---|---|
| `entity_key` | Concrete entity being dispatched |
| `entity_type` | Concrete entity type |
| `status` | Current workflow status |
| `action` | `spawn_agent` — the only action an adapter spawns a worker for |
| `agent_type` | Shark persona metadata for logging/provenance |
| `provider` | Requested provider vocabulary (`anthropic`, `openai`, `agy`) |
| `launcher` | Resolved launcher CLI (`claude`, `codex`, `agy`) |
| `model_class` | Resolved model class (`deep`, `balanced`, `fast`, or empty on direct route) |
| `model` | Requested model (preserve empty when unset) |
| `effort` | Optional reasoning-effort override (`low`, `medium`, `high`, `xhigh`) |
| `route` | Canonical chosen route (`<launcher>:<model>`) |
| `route_source` | Precedence source (`flag`, `config_step`, `workflow_step`) |
| `fallback_routes` | Ordered remaining fallback routes for pre-work fallback |
| `route_notice` | Advisory route diagnostic (for example, `missing_cli`) |
| `prompt` | Exact prompt payload — pass verbatim, never summarize or re-derive |
| `prompt_sha256` | Hex-encoded SHA-256 digest of `prompt` bytes (REQ-F-011) |
| `prompt_bytes` | Byte length of `prompt` |
| `result_contract` | `legacy` or `gate_result_v1` |
| `outcome_roles` | Per-outcome semantic role map when `result_contract == "gate_result_v1"` |

CLI adapters needing the prompt on disk use `shark next <key> --json --prompt-out <path>` and verify `prompt_sha256` before spawning. Store only hash, key, worker identity, and timestamps as provenance—never the rendered prompt.

## Result fields (adapter -> parent)

An adapter returns the worker identity and response text parsed as `context/worker-control-schema.yaml` (`kind`: `final`, `question`, `needs_council`, `blocked_external`, or `failed`):

| Field | Meaning |
|---|---|
| `worker_id` | Provider-assigned worker/agent identity for follow-up/resume |
| `session_id` | Parent's Shark claim session ID (`shark claim ... --field session_id`) |
| `kind` | `final`, `question`, `needs_council`, `blocked_external`, or `failed` |
| `recommended_outcome` | Present on `kind: final`; passed to `shark status advance --outcome` |
| `evidence` | Bounded `EvidenceRef` entries (never prompts or transcripts) |
| `gate_result` | Nested `GateResult v1` payload on `kind: final` when `result_contract == "gate_result_v1"` |

## Route selection & fallback policy

Route resolution is owned by Shark (`shark next`, `shark run`, and `shark admin routes` share one resolver). Adapters dispatch on `response.launcher` and `response.route` rather than hard-coding provider rules or writing manual route-metadata notes:

- **Branch A — Host-native subagent:** use only when `response.launcher` is the host's own CLI. Claim with `--route {response.route}` and a host-neutral session identity (never a host-specific shell variable). On a host-observed pre-work failure, release the claim with `shark release <key> --session "$SID" --outcome route_unavailable` and continue with the next entry of `response.fallback_routes`, passed via `--route`.
- **Branch B — External CLI (`shark run --once`):** use for any other launcher (`claude`, `codex`, or `agy` as a dispatched worker CLI; `agy` is scoped strictly as a dispatched worker CLI and not as a host adapter). `shark run --once` performs pre-work fallback automatically and records every attempt in `step_runs`.
- **Verification steps:** use Branch B unless the host's own CLI is `response.launcher`.

Execution provenance is recorded in `step_runs` by `shark claim --route` and `shark run` — do not write ad-hoc route-metadata notes or scrape external CLI session logs.

## Lease lifetime during external execution (B075)

The parent owns the lease for the entire worker lifecycle (claim -> supervisor heartbeat at `max(TTL/3, 1s)` -> result application -> release); the worker never claims, heartbeats, releases, or transitions. If renewal fails, stop the worker and never apply its result or re-claim under the stale handoff. Send one final heartbeat before calling `--apply-result` (which re-verifies the active session), and release using the same session on every exit path.

## `result_contract`-gated dispatch

- **`legacy`:** parse `RECOMMENDED OUTCOME:` / `PARENT NOTE:` and run `shark status advance`.
- **`gate_result_v1`:** write the raw `kind: final` envelope to a file and invoke:
  `shark run <entity-key> --apply-result <path> --run-id <run-id> --session <session-id>`
  It validates against `outcome_roles`, persists notes/kickbacks/transition atomically, and releases the lease automatically when `to_status` is terminal (call `shark release` afterward either way; release is idempotent).
- **Interrupted ingestion:** re-run `shark run <entity-key> --apply-result <result-file> --run-id <run-id> --session <session-id>` with the same result bytes (idempotent replay; conflicting payloads fail closed).

## Terminal worker policy & Resume

Use awaited foreground worker execution by default (process exit confirms completion) unless a provider documents a worker-retirement acknowledgement; actively terminate the host session after lease release. Same-worker follow-up or bounded replacement follows `shark-attack`'s `workflows/resume.md`.
