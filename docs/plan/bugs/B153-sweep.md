# B153 / B154 sibling sweep

Defect classes: (1) a dispatch is built or read differently by entity type, launcher or action, so a valid reply is lost; (2) an action dispatches a worker without a lease.

| Place | Same fault? | Evidence |
|---|---|---|
| `claude` command and reply, bug + `gate_result_v1` | Yes, fixed (B153) | `claude_dispatcher.go`: always `--output-format json` |
| `claude`, all other entity types and contracts | No | already JSON; guard asserts one command per launcher |
| `codex` reply | Yes, fixed | stderr progress over 256 KiB refused a valid stdout reply (`dispatcher.go` `validateCapturedStreams`) |
| `agy` command and reply | No | always JSON, no entity or contract branch |
| `codex` / `agy` status-command block | Different fault, filed TD-314 | only `buildClaudeArgs` passes `--disallowedTools` |
| `codex` / `agy` model and token telemetry | No (telemetry only) | reply is not affected |
| Lease: `check_or_resume` | Yes, fixed (B154) | removed from `runActionDoesNotDispatch` |
| Lease: `spawn_agent`, `advance_status`, `cascade` | No | take a lease; guard covers every action type |
| Lease: `pause`, `wait_for_triage`, `archive` | No | dispatch nothing (controller guard test) |
| Lease: cascade children | No | same `acquireRunLease...` path as top level |
| Route resolution and preflight for `check_or_resume` | Yes, fixed by the same change | `run_preflight.go` uses the same predicate |
| Cascade Question-block walk | Yes, fixed by the same change | `check_or_resume` child now counts as live work |
| `shark next` mapping of `check_or_resume` | No | maps to `spawn_agent` (`next_action.go`) |
| Saving a refused reply: gate, outcome, invalid envelope, rejected transition, failed status re-read | Same for all types | `refused_reply.go`; stdout over 256 KiB is discarded at capture, so nothing is kept there |
| Independent review CLI (`skills/quality/context/independent-review-cli.md`) | Possible, fixed | callers that parse JSON now use `--output-format json` |
| Question responder refusal | Not kept, by design | short handoff line, not a paid review |
| Bug-only worktree, workdir and stall handling | No, intentional | `run_session*.go`, `bugStalled`, `stopsRun`; none changes the command or the reply |

Guards: `internal/cli/commands/dispatch_parity_guard_test.go` (entity types parsed from `internal/models`, launchers from `defaultDispatchers()`, actions from `action.ValidActionTypes`) and `internal/runner/b153_dispatch_parity_test.go`.

## Review prompts

The prompt did not cause B153: the worker's reply was valid and the launcher read it wrong.

| Entity | Review instructions | Reply format |
|---|---|---|
| bug | `_code_review_process_body` (shared) plus bug repair contract | `_gate_result_directive` (shared) |
| change | `_code_review_process_gate_result` (shared body) | `_gate_result_directive` (shared) |
| feature | own text (tier check, four parts) | `_gate_result_directive` (shared) |
| task | no review step; `_shared/code_review.md` uses the shared body | outcome line |
| tech debt | no review step | `_gate_result_directive` (shared) |

The dispatch paragraph that feature copied is now `_code_review_dispatch`; all 68 rendered prompts are unchanged. The copied quality blocks in development prompts are already filed as TD-242.
