---
research_schema: 2
rigor: complex
categories:
  - backend
  - api
  - data
  - workflow_operations
  - documentation
related_work: true
---

# Research Report: E07-F46 — Route work by model or model class across Claude, Codex and agy

## Scope

### Bounded scope

E07-F46 adds model-class and explicit-route dispatch across Claude (`claude`), Codex (`codex`), and Antigravity (`agy`) CLIs, with ordered pre-work fallback, execution provenance logging (`step_runs`), and model-family reviewer independence checks. Per `docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/feature.md` and standing council ruling `R-2026-12-28-03` (`docs/product/direction.md`), delivery is organized into two sequential phases inside one feature:

- **Phase 1 — Route (PR 1):** zero-dependency leaf package `internal/modelclass` (`deep`, `balanced`, `fast`); `.sharkconfig.json` `routing` block (`classes` replace-only lists + `steps` overrides); workflow YAML `class` field (mutually exclusive with `provider`/`model`); single route resolver shared by `shark next`, `shark run`, and `shark admin routes`; `.model_class` unconditional template var plus `isAgy` and class template helpers for `E07-F47`; `AgyDispatcher` (`internal/runner/`) plus Claude JSON envelope reported-model/output-token parsing; Schema v37 -> v38 migration adding `step_runs` with fresh-vs-upgraded parity; pre-work fallback on uninstalled CLI, rejected model/effort, auth failure, or zero-output-token quota error; `--route` flag on `shark next` / `shark run` / `shark claim`; and host-portable `skills/shark-rider/` updates compatible with `E07-F48`.
- **Phase 2 — Trust (PR 2):** `independent_of` declarations on canonical review steps; single batched SQL hierarchy query on `step_runs` (`TD-299`); model-family equivalence matching (`claude:opus` == `agy:claude-opus-5-5`) with `2A-degrade` single-route warning vs. strict filtering on multi-route configs or explicit `--route` collisions; `--allow-same-model "<reason>"` owner override recorded in `step_runs`; partway review/QA/approval rerun when only the step's own report changed vs. pause on non-review partway failure; and full hermetic acceptance coverage (deep-review F7).

**Out of scope:** instruction-level prompt tuning (`E07-F47`), `shark admin rider` packaging/distribution (`E07-F48` / `E38-F13`), `providers/antigravity.md` host-adapter conformance (`E38-F10`), Copilot launcher, separate routing catalog files, signed host receipts, durable attempt journals, and any storage beyond `step_runs` (`R-2026-12-21-01`). Deferred bugs `B120` and `B121` (`R-2026-12-28-01`) remain separate work items sequenced beside E07-F46.

### Shared vocabulary

- **Model class (`model_class`):** one of `deep`, `balanced`, `fast` (`internal/modelclass`), expressing required model capability independent of entity `size` and `rigor`/complexity tier.
- **Route:** canonical `<launcher>:<model>` pair (e.g., `claude:opus`, `codex:gpt-5.3-codex`, `agy:gemini-4-neon`). Legacy workflow `provider` values map to launchers (`anthropic` -> `claude`, `openai` -> `codex`).
- **Launcher:** executable CLI adapter in `internal/runner` (`claude`, `codex`, `agy`). Distinct from model maker because `agy` can run Claude models (e.g., `agy:claude-opus-5-5`).
- **Model family:** normalized maker+tier identity used for independence comparisons so `claude:opus` and `agy:claude-opus-5-5` collide while `claude:opus` and `claude:sonnet` do not.
- **Pre-work failure:** a recognized CLI/provider error (missing binary, rejected model/effort, not signed in, or quota exceeded) with zero reported output tokens, eligible for ordered fallback.
- **Partway failure:** any failure with output tokens > 0, missing token signal, or unrecognized error; pauses for mutating steps and reruns on the next route only for review/QA/approval steps whose changes are confined to their own report.
- **`step_runs`:** Schema v38 SQLite/Turso log table recording each worker execution's entity, step, route, reported model, outcome/result, and any `--allow-same-model` override reason.

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/feature.md
- [x] `affected_implementation_or_contract` — Evidence: internal/runner/dispatcher.go, internal/runner/claude_dispatcher.go, internal/runner/codex_dispatcher.go, internal/runner/claude_envelope.go, internal/runner/controller_run.go, internal/runner/controller_spawn.go, internal/config/config.go, internal/config/manager.go, internal/config/workflow/schema.go, internal/config/workflow/steps.go, internal/config/action/orchestrator.go, internal/db/db.go, internal/db/migrations.go, internal/db/health_table_shapes.go, internal/cli/commands/next.go, internal/cli/commands/next_resolve.go, internal/cli/commands/run.go, internal/cli/commands/run_leases.go, internal/cli/commands/run_session_prepare.go, internal/cli/commands/claim.go, internal/cli/commands/admin.go, internal/templates/orchestrator_funcs.go, skills/shark-rider/verbs/run.md, skills/shark-rider/context/host-adapter-contract.md
- [x] `related_work` — Evidence: docs/plan/E07-enhancements/epic.md, docs/plan/E07-enhancements/E07-F47-audit-prompts-and-skills-then-add-model-class-guid/feature.md, docs/plan/E07-enhancements/E07-F48-distribute-and-install-shark-rider-from-the-shark/feature.md, docs/product/direction.md, docs/product/progress.md, docs/product/cross-epic-integration-map.md, docs/plan/changes/CC-055.md, docs/plan/changes/CC-056.md, docs/review/consolidation-2026-12-27/plan-docs/deep-review.md
- [x] `pattern_contract` — Evidence: internal/entitytype/workflow.go, internal/sharkdata/validate_refs.go, internal/services/harness_service.go, internal/db/baseline_triggers.go, internal/config/workflow/validator.go, internal/runner/gate_ingest.go, internal/runner/outcome_routing.go
- [x] `dependency_impact` — Evidence: internal/config/workflow/canonical_provider_test.go, internal/runner/rework_matrix_test.go, internal/runner/rework_routes_test.go, internal/cli/commands/next_golden_test.go, internal/services/claim_service.go, internal/cli/commands/run_apply_result.go
- [x] `cross_boundary_risks` — Evidence: internal/runner/controller_run.go, internal/cli/commands/next_resolve.go, internal/cli/commands/run_leases.go, internal/runner/gate_ingest.go, internal/runner/claude_dispatcher.go, internal/db/health_table_shapes.go, skills/shark-rider/verbs/run.md
- [x] `alternatives` — Evidence: docs/product/progress.md, docs/product/direction.md, docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/feature.md

## Capability map

E07-F46 **creates** a new cross-cutting model-routing and execution-provenance capability (shared resolver, `agy` launcher, ordered fallback, `step_runs`, and model-family independence) while **extending** Shark's existing config, workflow, runner, template, DB migration, CLI, and Rider surfaces. Parent `E07` (`docs/plan/E07-enhancements/epic.md`) is a placeholder enhancements epic with no parent PRD or parent research report; authoritative upstream direction comes from `docs/product/direction.md`, `docs/product/progress.md`, and `docs/review/consolidation-2026-12-27/plan-docs/deep-review.md`.

| Capability / Source | Decision | Rationale & Boundary |
|---|---|---|
| `internal/entitytype` & `internal/gateresult` leaf-package pattern | **REUSE** | Model `internal/modelclass` on these zero-dependency leaf packages so `config`, `workflow`, `sharkdata`, `runner`, `templates`, and `cli` share one canonical `deep`/`balanced`/`fast` enum without import cycles. |
| `internal/sharkdata/validate_refs.go` (`sharkAttackValidCapabilityProfiles`, `D-008`) | **EXTEND** | Import `internal/modelclass` for roster `capability_profile` validation while keeping `D-008` ("roster `capability_profile` grants no selection, claim, routing, or status authority") intact (`R-2026-12-28-03`). |
| `internal/config/config.go` & `internal/config/manager.go` (`.sharkconfig.json` loader) | **EXTEND** | Add `Routing *RoutingConfig` parsed in `Manager.Load()` via an explicit section parser (preserving unknown fields in `RawData`, failing loudly on malformed `routing` entries). |
| `internal/config/workflow/` & `internal/config/action/` (`E35-F01` steps schema) | **EXTEND** | Add `class` and `independent_of` to `Step` and `OrchestratorAction`/`PopulatedAction`; validate mutual exclusion of `class` vs `provider`/`model` and validate `independent_of` step targets. Keep legacy `provider`/`model` loading intact. |
| `internal/runner` (`E22` `AgentDispatcher`, `DispatchPreflighter`, `ClaudeDispatcher`, `CodexDispatcher`, `RunController`) | **EXTEND** | Reuse `AgentDispatcher`, `DispatchPreflighter`, `execAndCapture`, and `joinCommand`; extend `claude_envelope.go` for reported model & output tokens; add error classifiers for Claude/Codex and pre-work/review-partway fallback loop in `RunController`. |
| `internal/runner` `AgyDispatcher` | **NEW** | New `AgentDispatcher` + `DispatchPreflighter` implementation invoking `agy -p` with `--model`, `--effort`, `--output-format`, and response extraction for both `legacy` and `gate_result_v1` contracts. |
| `internal/routing` (or focused route-resolver package) | **NEW** | Single pure route resolver called by `shark next`, `shark run`, `shark admin routes`, and pre-claim preflight: precedence (`--route` > `routing.steps` > workflow step), replace-only class lists, CLI availability filtering, and Phase 2 independence filtering. |
| `internal/db` Schema v37 (`E43-F01` baseline, migrations, health table shapes, triggers) | **EXTEND** | Bump `CurrentSchemaVersion` `37 -> 38`; add `step_runs` table and `(entity_type, entity_key, step)` index to `baseline_tables.go`, `migrations.go`, and `health_table_shapes.go` with fresh-vs-upgraded SQLite + Turso/`sqld` parity. |
| `work_sessions` (`E13`/`E36` sprint analytics) | **REUSE** (leave untouched) | `work_sessions` has one row per claim and feeds sprint analytics (`X-16`); E07-F46 must NOT overload it for per-step routing logs (`step_runs` is separate). |
| `E34-F01` `HarnessIdentity.Vars()` & `internal/templates/orchestrator_funcs.go` | **EXTEND** | Mirror `HarnessIdentity.Vars()`'s unconditional-key invariant (`D-F01-07`) for `.model_class` (`""` on direct pins) and add `isAgy` plus class helpers (`isDeep`/`isBalanced`/`isFast` or `isModelClass`) for downstream sibling `E07-F47`. |
| `E07-F47` (Prompt audit & model-class guidance, `draft`) | **EXTEND** (downstream consumer) | E07-F46 provides the `.model_class` var and `isAgy`/class helpers seam so `E07-F47` Step 3 can branch templates without modifying routing code. |
| `E07-F48` / `E38-F13` (Shark Rider distribution, `draft`) | **REUSE** (constraint) | Keep all `skills/shark-rider/` edits host-portable (no Claude-only `$CLAUDE_SID` assumptions) so `E07-F48` can package them cleanly. |
| `CC-055` (Claude-first reviews, merged `120a90e8`) & `skills/shark-rider/` manual Codex fallback | **EXTEND** (supersedes manual fallback) | Replaces hand-written host rules and manual Codex fallback in `skills/shark-rider/verbs/run.md` and `context/host-adapter-contract.md` with resolver-driven `launcher`/`model`/`class` and `--route`. |
| `CC-056` (6 review gates on Sonnet `high`, `completed`) | **CONTRADICTS** draft `feature.md` Decision 2 -> **REUSE** per `R-2026-12-28-03` | `feature.md` predated `CC-056` and proposed moving `feature.code_review` to Opus. `R-2026-12-28-03` resolves the contradiction via `2A-degrade`: preserve `CC-056` (`balanced`/`sonnet`/`high` on all 6 gates, `xhigh` on `feature.code_review`) while declaring `independent_of` in YAML. |
| Cancelled `E41` (`archive/E41-c2099442`) | **CONTRADICTS** (ceremony dropped) | Salvages intent classes, single resolver, replace-only lists, safe fallback, model-family independence, and route preview; explicitly rejects versioned catalog files, signed receipts, durable attempt journal/state machine, and Copilot launcher (`R-2026-12-21-01`). |
| `E40` X-07/X-08 `shark run --json` stdout contract (`cross-epic-integration-map.md`) | **REUSE** (preserve) | Any `RunResult`/`StageLog` additions must be additive (`omitempty`) and preserve pure single-JSON stdout on `shark run --json`. |

## Findings

### 1. Render-order inversion required for `.model_class` (`backend`, `workflow_operations`)

Currently, both `shark next` (`internal/cli/commands/next_resolve.go:230-281`) and `shark run` (`internal/runner/controller_run.go:208-259`) populate template `vars` and call `actionSvc.GetStatusActionPopulated(ctx, status, vars)` **before** any dispatcher or route selection happens (`controller_spawn.go:118` only selects a dispatcher inside `prepareDispatch`, after the prompt is already rendered).

To satisfy `feature.md` ("The prompt is rendered after this, so it can see the class") and `R-2026-12-28-03` (unconditional `.model_class` var mirroring `HarnessIdentity.Vars()` in `internal/services/harness_service.go:47-63`), both `next_resolve.go` and `controller_run.go` must:
1. Read unpopulated action metadata (`actionSvc.GetStatusAction(ctx, status)`).
2. Run the single shared route resolver (which determines `class`, candidate routes, and chosen `launcher:model`).
3. Insert `vars["model_class"] = resolved.Class` unconditionally (`""` on direct `launcher:model` pins so Go `text/template` typed helpers never fail with `"invalid value; expected string"` per `D-F01-07`).
4. Render the template via `GetStatusActionPopulated` (or `action.ToPopulatedAction(vars)`).
5. In `internal/cli/commands/next_golden_test.go:108-117`, verify that adding `"model_class": ""` keeps all existing rendered golden prompts byte-identical.

### 2. Pre-claim preflight currently blocks multi-route fallback (`backend`, `workflow_operations`)

`internal/cli/commands/run_leases.go:123-175` (`acquireRunLeaseForRunnableAction` -> `preflightRunnableActionRoute`) inspects `workflowAction.Provider` directly and calls `dispatcher.Preflight` (which runs `exec.LookPath`) **before** claiming or entering `RunController.Run`. If a class list is `["claude:opus", "codex:sol", "agy:gemini-4-neon"]` and `claude` is absent on `PATH`, the current preflight aborts `shark run` before fallback can try `codex` or `agy`.

With the shared route resolver, pre-claim preflight must resolve through the same candidate pipeline (skipping missing CLIs and dropping non-independent routes in Phase 2), preflighting the winning candidate and failing pre-claim only when zero usable routes remain (or when independence blocks all routes without `--allow-same-model`).

### 3. Config loading, workflow projection, and canonical test coupling (`backend`, `workflow_operations`)

- **Manual JSON hydration:** `internal/config/manager.go:30-56` unmarshals `.sharkconfig.json` into `rawData map[string]interface{}` and delegates to per-section parsers (`parseWebConfig`, `parseObservabilityConfig`, `parseAdvanceGuardConfig`, etc.). Adding `Config.Routing` requires adding a `parseRoutingConfig(rawData)` parser in `internal/config/manager.go` that returns validation errors loudly on invalid class names, malformed `launcher:model` tokens, or empty class lists, rather than silently returning `nil`.
- **Workflow schema projection:** `internal/config/workflow/schema.go:116-175` (`Step`), `internal/config/workflow/steps.go:406-416` (`buildWorkflowMapsFromSteps`), `internal/config/action/orchestrator.go:14-42` (`OrchestratorAction`), and `internal/config/action/service.go:70-85` (`PopulatedAction`) must propagate `Class` and `IndependentOf`. `internal/config/workflow/validator.go` (`validateRouteBased`) must reject any step declaring both `class` and `provider`/`model`, reject unknown class names (via `internal/modelclass`), and validate `independent_of` `<entity>.<step>` references.
- **Canonical workflow inventory & pinned tests:** All 7 shipped workflow YAMLs under `internal/sharkdata/default_data/workflow/` contain 31 `spawn_agent` steps (currently `provider: anthropic` + `model: opus|sonnet|haiku`). Two test suites pin raw step provider/model tuples and will break unless updated to assert resolved defaults:
  1. `internal/config/workflow/canonical_provider_test.go` (`assertDispatchActionsSetProvider` and `TestCanonicalVerificationStepsUseClaude` pinning the 6 `CC-056` review gates to `anthropic`/`sonnet`/`high`).
  2. `internal/runner/rework_matrix_test.go:69-99` (`reworkBaselineTuples`, pinning 28 shipped step tuples as `agent|provider|model|effort|skills`, also asserted via `rig.assertBaselineTuples` in `internal/runner/rework_routes_test.go:73`).

### 4. Launcher/provider naming normalization and `NextResponse` wire API (`api`, `backend`)

Existing code and `skills/shark-rider/` use provider names (`anthropic`, `openai`, `codex`) in `defaultDispatchers()` (`internal/cli/commands/run_session_prepare.go:77-80`), `NextResponse.Provider` (`internal/cli/commands/next.go:63`), and workflow YAMLs, while E07-F46 routes use `launcher:model` (`claude:<model>`, `codex:<model>`, `agy:<model>`).

- `defaultDispatchers()` must register `"claude"` alongside `""`/`"anthropic"`, `"codex"` alongside `"openai"`, and `"agy"` -> `runner.NewAgyDispatcher()`.
- `NextResponse` (`internal/cli/commands/next.go`) must preserve existing `provider`, `model`, `effort` fields for backward compatibility while adding additive `launcher`, `class` (or `model_class`), `route`, and ordered fallback/candidate metadata needed by Rider when a host-native subagent hits quota.
- `shark claim` (`internal/cli/commands/claim.go:111-175`) already accepts `--harness`, `--harness-version`, `--harness-model`. Adding `--route <launcher:model>` lets Rider record the dispatched worker's actual route (e.g., Sonnet subagent spawned by an Opus host — Acceptance Check 11) into `step_runs` without conflating it with the host's harness identity.
- `shark admin routes` attaches cleanly under `adminCmd` (`internal/cli/commands/admin.go:9-31`), supporting human table and `--json` output without spawning any model.

### 5. `agy` CLI capabilities, Claude envelope parsing, and dual result contracts (`backend`, `workflow_operations`)

- **`agy` CLI flags verified locally** (`/home/jwwel/.local/bin/agy --help`): supports `-p`/`--print`, `--model`, `--effort` (`none|low|medium|high|xhigh|max`), `--output-format` (`text`, `json`, `stream-json`), `--print-timeout` (default `0s`), `--dangerously-skip-permissions`, `--mode`, and `--disable-slash-commands`.
- **Dual result-contract boundary:** `internal/runner/outcome_routing.go:103-140` (`recommendedOutcome`) already tolerates leading narration because it scans whole trimmed lines for `RECOMMENDED OUTCOME:`. By contrast, `internal/runner/gate_ingest.go:40-44` (`GateIngestRequest.EnvelopeBytes`) strictly requires the **entire** trimmed worker reply to be the `worker-control` JSON envelope so prose mentioning JSON is never accepted. Because `agy` replies can include narration before the result (`feature.md`), `AgyDispatcher` must populate `DispatchResult.WorkerReply` cleanly (mirroring `ClaudeDispatcher` + `decodeClaudeEnvelope`, using `--output-format json` when `agy` returns a structured final-result envelope or strict transport decoding that strips CLI framing without weakening `IngestGateResult`'s anti-prose-injection invariant).
- **Claude envelope extension:** `internal/runner/claude_envelope.go:18-88` currently reads only `type`, `subtype`, `is_error`, and `result`. Extending `readClaudeFields` to capture reported model (from `model` / `modelUsage`) and output tokens (from `usage.output_tokens`) supplies both `step_runs.reported_model` and pre-work zero-token fallback detection. Note: `internal/runner/claude_dispatcher.go:154-160` switches `bug` `gate_result_v1` steps to `--output-format text`; specification must explicitly decide whether those steps keep `text` mode (using requested model + exit/stderr classification) or decode via JSON envelope.
- **Error classification fixtures:** Each launcher (`claude`, `codex`, `agy`) should own a pure classifier function (`ClassifyFailure(result, err)`) returning a typed failure class (`missing_cli`, `rejected_model`, `auth_required`, `quota_exhausted`, `unrecognized`) plus observed `output_tokens`, tested hermetically against saved real CLI output fixtures (including `agy` exit code 3 JSON quota error, exit code 1 unknown model / unsupported effort such as Carbon + `xhigh`, Claude usage-limit JSON, and Codex quota stderr).

### 6. Schema v37 -> v38 (`step_runs`), exhaustiveness guards, and batched hierarchy query (`data`)

- **Current schema:** `internal/db/db.go:43` pins `CurrentSchemaVersion = 37`.
- **Parity & exhaustiveness guards:** Schema v37 introduced strict structural verification:
  - `internal/db/baseline_tables.go` defines fresh DB DDL (`initializeFreshV37Schema` -> v38).
  - `internal/db/migrations.go` runs strictly ascending `versionedMigrations` in a single transaction (`version 38`).
  - `internal/db/health_table_shapes.go:16-43` (`baselineTableColumnSignatures`) lists the exact `cid:lower_name:notnull:pk` signature of every non-FTS table, enforced by `TestSchemaV37_ExhaustivenessGuards` (`internal/db/v37_cutover_test.go:230`). Adding `step_runs` MUST update `baseline_tables.go`, `migrations.go`, and `health_table_shapes.go` together and verify fresh-vs-upgraded parity on both local SQLite and Turso/`sqld` (`internal/db/dual_backend_sqld_test.go`).
  - `internal/db/baseline_triggers.go:75-88` (`cascadeTargetTemplates`) auto-generates polymorphic `AFTER DELETE` triggers for key-based tables (`entity_claims`, `work_sessions`). Specification must decide explicitly whether `step_runs` is added to `cascadeTargetTemplates` (cleaning up rows when an entity is deleted) or intentionally excluded as an immutable audit log (with an explicit allowlist entry if any exhaustiveness test checks triggers).
- **Batched hierarchy query (`TD-299`):** `step_runs` should be indexed on `(entity_type, entity_key, step)` with exact uppercase canonical `entity_key` matching (never `UPPER(entity_key)` in `WHERE`, which defeats index use per `TD-299` item 5). For hierarchical independence checks (`feature.approval` checking all `task.development` rows under a feature; `epic.integration_review` checking all child features/tasks under an epic), use a **single SQL query** joining `tasks`/`features` by foreign key (`feature_id` / `epic_id`) against `step_runs` rather than N+1 per-child queries.

### 7. Cross-boundary risks (`backend`, `api`, `data`, `workflow_operations`)

1. **Silent mutation before fallback (data/code corruption):** If a mutating step (`task.development`, `bug.development`, `change.development`) edits files and then fails with a quota/network error whose token count is omitted or zero due to CLI framing, falling back would run a second model over dirty files. Guard: treat "before any work" strictly as `(recognized pre-work error) AND (explicitly confirmed 0 output tokens or pre-execution CLI rejection such as exit 1 unknown model / exit 3 quota / missing binary)`; anything ambiguous pauses.
2. **Partway review rerun vs. `gatepersist` replay (`B120` boundary):** Phase 2 permits rerunning a review/QA/approval step on the next route if it failed partway and changed only its own report. On `gate_result_v1` steps, the controller must check dirty git state (ensuring no tracked/untracked files outside the step's report/run directory changed, reusing `internal/runner/review_status.go` helpers) AND ensure a previously persisted valid `gatepersist` result is never overwritten or silently re-run.
3. **Stock default deadlock under `CC-056`:** Without `2A-degrade`, adding `independent_of: [task.development]` to `feature.approval` / `feature.code_review` while stock defaults map `balanced` solely to `claude:sonnet` would pause every out-of-the-box review. `R-2026-12-28-03`'s single-route degrade vs. multi-route/`--route` strict enforcement eliminates this deadlock while keeping strict independence whenever a project configures alternatives or passes a colliding `--route`.
4. **Rider host portability (`E07-F48` / `E38-F10`):** `skills/shark-rider/verbs/run.md:60` currently contains `$CLAUDE_SID` and `Agent` tool terminology. Routing updates in `skills/shark-rider/` must describe host-native subagent vs. `shark run --once` dispatch neutrally and keep `agy` scoped as a dispatched worker CLI (not claiming `agy` host-adapter conformance ahead of `E38-F10`).
5. **Dual-caller drift between `shark next`, `shark run`, and `shark admin routes`:** Any divergence in route precedence, class resolution, CLI availability checks, or `.model_class` injection would violate Acceptance Check 4 and break `next_run_harness_parity_test.go`-style guarantees. All three callers plus pre-claim preflight must invoke the exact same resolver function.

### 8. Alternatives considered (`backend`, `data`, `workflow_operations`)

| Decision Point | Alternatives Considered | Chosen Approach & Rationale |
|---|---|---|
| Shared class enum location (`F5` / `D-008`) | (A) Export from `internal/sharkdata`; (B) Put in `internal/models`; (C) Zero-dep leaf package `internal/modelclass`. | **(C) `internal/modelclass`** (`R-2026-12-28-03`). Mirrors `internal/entitytype` and `internal/gateresult`, avoids import cycles (`config`/`workflow` must not import `sharkdata` or heavy `models`), and keeps `D-008` roster non-authority intact. |
| Per-step execution provenance storage | (A) Reuse `work_sessions`; (B) Filesystem JSON attempt journal (cancelled `E41`); (C) New SQLite/Turso table `step_runs` (Schema v38). | **(C) `step_runs` in Schema v38.** `work_sessions` is one-row-per-claim and drives sprint analytics (`X-16`), so extra rows would corrupt metrics; filesystem sidecars violate `R-2026-12-21-01`. |
| `CC-056` vs. `independent_of` conflict | (A) Revert `CC-056` and move review gates back to `deep`/`opus` (`2B`); (B) Omit `independent_of` from canonical YAML; (C) Keep `CC-056` (`balanced`/`sonnet`) + declare `independent_of` + degrade single-route defaults with warning (`2A-degrade`). | **(C) `2A-degrade`** (`R-2026-12-28-03`). Preserves owner's `CC-056` cost/latency choice, ships `independent_of` metadata out of the box, and enforces strict independence as soon as `>= 2` routes or a colliding `--route` is used. |
| Model independence comparison rule | (A) Exact `launcher:model` string match; (B) Different provider/maker required; (C) Model-family equivalence table. | **(C) Model-family equivalence** (`feature.md`, `R-2026-12-28-03`). Exact string misses `claude:opus` vs. `agy:claude-opus-5-5`; different-maker breaks Claude-first (`CC-055`) by forbidding Opus reviewing Sonnet. |
| Host-side Rider subagent provenance | (A) Cryptographic signed receipts (`E41`); (B) Trust `shark claim --route <route>`. | **(B) Trust `shark claim --route`** (`feature.md`, `R-2026-12-21-01`). Eliminates key-management/signature ceremony while recording Sonnet-under-Opus-host accurately (Check 11). |

## Decisions

### Complexity tier decision

- **Selected tier:** `COMPLEX` (`rigor: complex`).
- **Deciding signals and sources:**
  1. **New subsystem and new way for existing subsystems to work together:** E07-F46 introduces a cross-cutting routing and provenance subsystem (`internal/modelclass`, route resolver, `AgyDispatcher`, `step_runs` Schema v38 persistence, and hierarchical model-family independence) that alters the execution ordering between route resolution, pre-claim preflight, template rendering, and subprocess dispatch (`feature.md`; `internal/runner/controller_run.go`; `internal/cli/commands/next_resolve.go`; `internal/cli/commands/run_leases.go`).
  2. **Contract that several systems must change together:** `.sharkconfig.json` `routing`, canonical workflow YAMLs (`class` + `independent_of`), `shark next --json` wire API, `shark run`/`shark claim` flags, `internal/templates` vars/helpers (`E07-F47` seam), `internal/db` v38 schema/health guards, and host-portable `skills/shark-rider/` (`E07-F48` seam) must evolve in lockstep (`docs/product/direction.md` `R-2026-12-28-03`; `internal/config/workflow/canonical_provider_test.go`; `internal/runner/rework_matrix_test.go`).
  3. **Cost/trust/integrity path where mistakes can go unnoticed:** Misclassifying a partway failure on a mutating step could silently run a second model over half-edited files, and a flawed model-family check or hierarchy query could silently allow self-approval (`feature.md` Fallback & Independence sections; `internal/runner/gate_ingest.go`).
- **Required artifacts and gates:** Governed by `skills/quality/context/tier-matrix.md` for `COMPLEX` (not restated here).

### Governing product & technical decisions carried into specification

1. **Follow `R-2026-12-28-03` verbatim** for Owner Decisions 1–4 (`1A` Claude-only defaults, `2A-degrade` preserving `CC-056`, `4A` Sonnet default builds), `internal/modelclass` leaf package keeping `D-008`, Schema `37 -> 38`, batched `step_runs` hierarchy query (`TD-299`), unconditional `.model_class` + `isAgy`/class helpers, host-portable Rider updates, and no storage beyond `step_runs` (`R-2026-12-21-01`). *(Provisional reopen triggers from `R-2026-12-28-03`: benchmarked account-stable `agy` rankings, post-`CC-056` defect evidence or client directive overturning `CC-056`, or operator confusion over single-route unverified notices.)*
2. **Resolve routes before prompt rendering and before claim preflight** in both `next_resolve.go` and `controller_run.go`/`run_leases.go` through one shared resolver function.
3. **Expand and make acceptance checks hermetic (deep-review F7 / Note `9964`):** Specification and test plan must include a golden step-to-model table for Check 1, split Check 5 into hermetic `AgyDispatcher` fixture tests (both `legacy` and `gate_result_v1` with leading narration) plus a documented manual smoke run, use fixture model names for Check 9, and add explicit checks for partway review rerun, unrecognized error pause, single-attempt-per-route ceiling, `class`+`provider`/`model` mutual-exclusion rejection, `--route` precedence, unknown-author-model unverified notice, `--allow-same-model` reason persistence, and Schema `37 -> 38` fresh-vs-upgraded parity.
4. **Preserve `E40` (`X-07`/`X-08`) and `E34-F01` contracts:** Keep `shark run --json` stdout pure, `NextResponse` backward-compatible, and shipped prompt goldens unchanged when `.model_class` is `""`.
5. **Two-phase delivery inside `E07-F46`:** Deliver Phase 1 (Route: Checks 1–6, 8, 11 + schema/validation/precedence additions) as PR 1 and Phase 2 (Trust: Checks 7, 9, 10 + partway review rerun + unknown-author + override persistence) as PR 2, per `feature.md` Split review.

## Sources

- `docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/feature.md` — feature spec, acceptance checks, split review, owner decisions
- `docs/plan/E07-enhancements/epic.md` — parent epic E07
- `docs/plan/E07-enhancements/E07-F47-audit-prompts-and-skills-then-add-model-class-guid/feature.md` — downstream sibling consumer of `.model_class` and template helpers
- `docs/plan/E07-enhancements/E07-F48-distribute-and-install-shark-rider-from-the-shark/feature.md` — sibling Rider packaging & host-portability constraints
- `docs/product/direction.md` & `docs/product/progress.md` — standing rulings `R-2026-12-20-01`, `R-2026-12-21-01`, `R-2026-12-28-01`, `R-2026-12-28-03`
- `docs/product/cross-epic-integration-map.md` — `X-01`, `X-07`, `X-08`, `X-11`, `X-15`, `X-16` cross-epic boundaries
- `docs/review/consolidation-2026-12-27/plan-docs/deep-review.md` — F2, F5, F7 review findings (referenced by E07-F46 note `9964`)
- `docs/plan/changes/CC-055.md` & `docs/plan/changes/CC-056.md` — Claude-first reviews and Sonnet `high` review-gate policy
- `docs/architecture/shark-dispatch-prompt-assembly.md` — keyed `shark next` dispatch wire contract
- `internal/config/config.go`, `internal/config/manager.go`, `internal/config/workflow/schema.go`, `internal/config/workflow/steps.go`, `internal/config/workflow/validator.go`, `internal/config/workflow/canonical_provider_test.go`, `internal/config/action/orchestrator.go`, `internal/config/action/service.go`
- `internal/runner/dispatcher.go`, `internal/runner/claude_dispatcher.go`, `internal/runner/codex_dispatcher.go`, `internal/runner/claude_envelope.go`, `internal/runner/controller_run.go`, `internal/runner/controller_spawn.go`, `internal/runner/controller_spawn_result.go`, `internal/runner/outcome_routing.go`, `internal/runner/gate_ingest.go`, `internal/runner/review_status.go`, `internal/runner/rework_matrix_test.go`, `internal/runner/rework_routes_test.go`
- `internal/cli/commands/next.go`, `internal/cli/commands/next_resolve.go`, `internal/cli/commands/next_golden_test.go`, `internal/cli/commands/run.go`, `internal/cli/commands/run_leases.go`, `internal/cli/commands/run_session_prepare.go`, `internal/cli/commands/run_apply_result.go`, `internal/cli/commands/claim.go`, `internal/cli/commands/admin.go`
- `internal/db/db.go`, `internal/db/migrations.go`, `internal/db/health_table_shapes.go`, `internal/db/baseline_triggers.go`, `internal/db/v37_cutover_test.go`
- `internal/entitytype/workflow.go`, `internal/sharkdata/validate_refs.go`, `internal/services/harness_service.go`, `internal/services/claim_service.go`, `internal/templates/orchestrator_funcs.go`
- `internal/sharkdata/default_data/workflow/*.yaml` (7 canonical workflows, 31 `spawn_agent` steps)
- `skills/shark-rider/verbs/run.md` & `skills/shark-rider/context/host-adapter-contract.md`
- Local CLI verification: `/home/jwwel/.local/bin/agy --help`
- Bundled contracts: `shark data get research/recipes.yaml`, `shark skill get quality context/tier-matrix.md`
