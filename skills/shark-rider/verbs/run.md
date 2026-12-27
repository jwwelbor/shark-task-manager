# /shark-rider run — Dispatch Loop

Drive an entity (`E01`, `E01-F02`, `E01-F02-003`, `B001`, `CC-001`) or collection (`bugs`, `change-cards`, `tech-debt` via `shark {bug,change,td} list --json`) through its workflow. `/run <key>` is an alias.

## Contract & Ownership

```
loop: shark next {KEY} --json -> response.action -> dispatch -> apply/advance & release -> loop
```

`shark next` owns workflow routing and prompt assembly. Pass `response.prompt` verbatim (`--prompt-out <path>` for CLI adapters, verified against `response.prompt_sha256` and `response.prompt_bytes`). Do not build prompts from `shark get ... orchestrator_action` and do not load Shark skills or specialist agents from disk.

Do not claim a selected `BacklogItemView` directly. Only `shark next {KEY} --json` supplies a claimable dispatch response. The parent loop owns every claim, heartbeat, transition, and release; the child never claims, advances, releases, or heartbeats.

## Step 0 — Branch check

Check `git branch --show-current`:
- On `main`/`master` or an unrelated branch -> ask the user before proceeding.
- On the matching entity branch (`E##-F##`, `E##-F##-*`, `feature/E##-F##`, `fix/B###-*`, `change/CC-###-*`) -> continue.

## Step 1 — Read next dispatch response

### Rework stop before claim

```bash
KEY={KEY}
response=$(shark next "$KEY" --json) || exit 1
if jq -e '.rework_stop.should_pause == true' >/dev/null <<<"$response"; then
  jq -c '.rework_stop' <<<"$response"
  exit 0
fi
```

When `rework_stop.should_pause` is true, report `rework_stop` verbatim and stop without claiming (`shark status resume <key> --reason "<why>"` starts a new window, except when the pre-code planning circuit-breaker below applies).

**Pre-code planning circuit-breaker (`TD-276`):** Pre-code planning gates (`specification`, `test_planning`, `task_review`, and any `is_planning: true` step) are capped at **3 rework rounds**. When a pre-code planning rework stop fires (e.g., `task_review` or `specification` reaches 3 rounds or pauses on `rework_limit` / `no_progress`), or when a feature spec or task proposal adds a database table/migration contradicting epic architecture, **do not** run tactical `shark status resume` automatically; require an explicit Architect + Tech Director scope-cut / fail-closed boundary checkpoint before resuming.

Key wire fields on `response`:
- `response.action`: `spawn_agent`, `parallel_candidates`, `pause`, `archive`, or `error`
- `response.entity_key` / `response.entity_type` / `response.status`: concrete target entity and current status
- `response.prompt` / `response.prompt_sha256` / `response.prompt_bytes`: exact execution payload and digest
- `response.agent_type` / `response.provider` / `response.model` / `response.effort`: Shark routing metadata
- `response.result_contract` / `response.outcome_roles`: `gate_result_v1` vs `legacy`

## Step 2 — Execute `response.action`

### `spawn_agent`

**Questions for the client or the council never go to a worker.** When `response.entity_type` is `question`, check `response.current_responder` before you claim:
- `client`: do not claim and do not spawn. Show the person the Question with its recommendation and options, and stop. Record only their own answer, as `shark-attack`'s `context/client-escalation.md` describes. No agent answers as the client.
- `council`: follow `shark-attack`'s `workflows/deliberate.md` instead of this step.

Inspect live host workers and `shark claims --json` before claiming, and never dispatch into an unretired lingering worker for `response.entity_key`. Choose an adapter branch:

**Verification steps run on the requested provider.** For `code_review`, `qa`, `task_review`, `approval`, `feature_review` and `integration_review`, use Branch A only when this host's own subagents run `response.provider` models (Claude Code for `anthropic`). On any other host, including agy and Codex, use Branch B, so the host's model never verifies its own work in place of Claude.

**Branch A — Host-native subagent dispatch (`Agent` tool):**
1. Claim before spawning:
   ```bash
   SID=$(shark claim {response.entity_key} --by "$CLAUDE_SID" --field session_id)
   ```
   (For `question`, pass `--by <current_responder>`.)
2. Before spawning the worker, start a parent-owned lease supervisor (`shark heartbeat {response.entity_key} --session "$SID"`) renewing at `max(TTL/3, 1s)`. Starting the supervisor before spawning the worker ensures the claim does not lapse on long runs; treat any heartbeat failure as lease loss—stop the worker immediately and do not apply the result.
3. Spawn the host worker using an awaited foreground invocation (never a background worker without a documented retirement operation; see `context/host-adapter-contract.md`):
   - `subagent_type`: `shark-worker-<effort>` (`low`/`medium`/`high`/`xhigh`) if defined, else `general-purpose` (never a Shark persona name).
   - `model`: pass `response.model` when `response.provider == "anthropic"` and non-empty; never pass a non-Claude value to Claude's `Agent` tool.
   - Prompt: exactly `response.prompt`
   - Mode: single worker by default. Only recurse when the workflow prompt explicitly invokes a multi-agent skill or recipe.
4. Handle mid-run control envelopes (`context/worker-control-schema.yaml`):
   - Keep heartbeating the dispatched entity's own lease for the full consultation.
   - `kind: question`: route through `shark-attack`'s `workflows/route-question.md` and deliver the answer via `context/host-adapter-contract.md` and `workflows/resume.md`.
   - `kind: needs_council`: route through `shark-attack`'s `workflows/council.md`. If the council holds the work for the client, stop the worker, write the hold handoff (`workflows/resume.md` "### Handoff content") and release the entity; the open blocking Question holds it. For work inside provisional scope under a provisional ruling, keep the claim and let the worker continue.
   - `kind: blocked_external` or `kind: failed`: persist a blocker note (`shark create note ... --type blocker --session "$SID"`), advance with `blocked`, and release.
5. After terminal completion, issue one final heartbeat (if it fails, stop the supervisor and do not apply the result), stop the supervisor, and apply the result:
   - **`result_contract == "gate_result_v1"`:** write the raw `kind: final` envelope to a file and run:
     ```bash
     shark run {response.entity_key} --apply-result "$RESULT_FILE" --run-id "$RUN_ID" --session "$SID" [--workdir "$WORKDIR"]
     ```
     Apply structured review kickbacks through the coordinator. The coordinator validates findings and role-specific kickback rules deterministically (`kickback_rework` requires non-empty `kickbacks`; `route_rework` forbids `kickbacks`), then applies the parent outcome transition. If `--apply-result` rejects a malformed result, record a blocker note and surface the error to the user.
   - **Legacy steps:** resolve the workflow-configured outcome (`RECOMMENDED OUTCOME: <key>`; No outcome at all → treat as `blocked` and record a blocker note; persist `PARENT NOTE:` via `shark create note --session "$SID"`), then advance:
     ```bash
     shark status advance {response.entity_key} --outcome "$OUTCOME" --session "$SID" --from-status "{response.status}" [--workdir "$WORKDIR"]
     ```
6. Release the lease, always: on every success, failure, or exception path run:
   ```bash
   shark release {response.entity_key} --session "$SID" --outcome "$OUTCOME"
   ```
   and terminate the host worker session (`TaskStop` or host equivalent). If the worker fails or throws, still release the lease, record a blocker note if possible, and stop.

**Branch B — External CLI (`shark run --once`):** launches the CLI for the provider the workflow names (`anthropic` starts the Claude CLI, `openai` starts Codex) and owns the claim, heartbeat, result and release:
```bash
shark run "$KEY" --once [--workdir "$WORKDIR"]
```

**Branch C — Codex fallback**, only when the Claude route is unavailable: follow `context/host-adapter-contract.md` "Codex fallback".

On Branches B and C:
- Record explicit route metadata (`requested_provider`, `requested_model`, `dispatched_provider`, `dispatched_model`, `fallback_used: true|false`, and fallback reason) on the note/result. Never silently substitute a route, assert cross-provider semantic equivalence, or scrape `$CODEX_HOME/sessions` JSONL logs.

Return to Step 1 with `{KEY}` (for bugs, stop and report if the resulting status equals the dispatched status).

### `parallel_candidates` (fork)

When `response.selection_reason == "parallel_tie"`, evaluate integration safety via `/shark-rider plan` rules (`depends_on`/`blocks`/`links` and any `DANGLING_RELATIONSHIP` warning), pick a safe subset (one or more), and reenter Step 1 via `shark next <child-key> --json` for each chosen candidate.

### `pause`

Report `response.prompt`, any `response.error`, and any `response.rework_stop`. Stop.

### `archive`

Report done. Stop.

### `error`

Report `response.error` and stop. Do not retry blindly.

## Resuming

Re-invoke `/shark-rider run {KEY}` to pick up from `shark next {KEY} --json`. For an interrupted `gate_result_v1` ingestion, re-run `shark run {KEY} --apply-result <result-file> --run-id <run-id> --session "$SID"` with the same accepted envelope bytes.
