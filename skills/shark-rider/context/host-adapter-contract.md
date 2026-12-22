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
| `provider` | Requested provider (e.g. `anthropic`, `openai`, `codex`) |
| `model` | Requested model (preserve empty when unset) |
| `effort` | Optional reasoning-effort override (`low`, `medium`, `high`, `xhigh`) |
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

## Route selection & Codex fallback policy

Prefer the exact requested `provider` and `model`. When an Anthropic/Claude route is unavailable, select an explicit Codex CLI model discovered via the same Codex CLI using owner capability-tier analogies (`Codex Astra ↔ Claude Fable`, `Codex Sol ↔ Claude Opus`, `Codex Terra ↔ Claude Sonnet`, `Codex Luna ↔ Claude Haiku`).

**Codex fallback.** `shark run --once` always starts the CLI for the workflow's provider; `--harness` only labels the run and does not switch it. So the parent runs Codex itself: claim and heartbeat as in `verbs/run.md` Branch A steps 1-2, then start Codex in place of step 3, then apply the result and release as in steps 5-6.

```bash
shark next "$KEY" --json --prompt-out "$PROMPT_FILE"
codex exec -s workspace-write --skip-git-repo-check -m "$CODEX_MODEL" \
  -c model_reasoning_effort="$EFFORT" -o "$RESULT_FILE" - < "$PROMPT_FILE"
```

Record `requested_provider`, `requested_model`, `dispatched_provider`, `dispatched_model`, and `fallback_used` explicitly (never silently substitute a route, assert cross-provider semantic equivalence, or scrape `$CODEX_HOME/sessions` JSONL logs).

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
