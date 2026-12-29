---
feature_key: E07-F46
title: Route work by model or model class across Claude, Codex and agy — Combined Spec
status: specification
complexity_tier: COMPLEX
last_updated: 2026-12-28
references:
  - feature.md
  - research-report.md
  - ../epic.md
  - ../../../product/direction.md
  - ../../../product/progress.md#r-2026-12-28-03
  - ../../../product/cross-epic-integration-map.md
  - ../../../review/consolidation-2026-12-27/plan-docs/deep-review.md
  - ../../../../dev-artifacts/2026-12-28-council-e07-f46-decisions/brief-and-packet.md
  - ../../changes/CC-055.md
  - ../../changes/CC-056.md
---

# E07-F46: Route work by model or model class across Claude, Codex and agy — Specification

This is the combined requirements and architecture spec for E07-F46. It is incremental over:

- `feature.md` in this directory. It holds the problem statement, the user outcomes, the E41 salvage table and the original acceptance checks. This spec does not restate them.
- `research-report.md` in this directory. Its Capability map names the capabilities this feature reuses and extends, and it is cited by row below.
- Council ruling `R-2026-12-28-03` (`docs/product/direction.md`, record in `docs/product/progress.md#r-2026-12-28-03`). It settles owner decisions 1–4 and the guardrails.

Parent epic `E07` (`../epic.md`) is a placeholder enhancements epic. It has no PRD sections, no architecture doc, no `E07-interaction-map.md` and no `E07-cross-epic-map.md`. Requirements therefore trace to `feature.md` sections, to `R-2026-12-28-03`, to `R-2026-12-21-01`, to deep-review findings F2, F5 and F7, and to feature decision notes `9964` and `10366`, rather than to epic PRD sections.

## 0. Pre-work guard report

**Product critical path**
- `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
- `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
- `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
- `unresolved prerequisite: docs/plan/product-critical-path.md missing`
- **Gate name:** none can be named, because the critical-path file is absent.
- **Relationship to the gate:** cannot be stated without a named gate.
- **Executable advancement evidence:** none yet. This is a specification step. Live evidence for later steps is the documented agy smoke run (AC-05b) and `shark run` against a real entity (AC-06).
- **Side-quest call:** proceed. The work is scheduled by council ruling `R-2026-12-28-03` (`WHEN: now`), and this brownfield repository records the missing D01–D14 documents as a known gap (`docs/product/progress.md`, `R-2026-12-28-03` "Missing Product Docs").

**Standing direction (`docs/product/direction.md`)**

| Ruling | Applies how |
|---|---|
| `R-2026-12-20-01` | Architecture is verified against source code, not against `docs/architecture/`. Every file reference below was read on 2026-12-28. |
| `R-2026-12-21-01` | No storage beyond `step_runs`, no filesystem sidecars, no signatures, no attempt journal and no new state machine. The design below keeps to this. |
| `R-2026-12-28-01` | `B120` and `B121` stay separate work sequenced beside this feature. This spec only defines the boundary with them (REQ-F-021). |
| `R-2026-12-28-03` | **Provisional** (it lists reopen triggers). It governs class defaults, `2A-degrade`, the leaf package, schema `37 -> 38`, the batched query, the template seam and Rider portability. REQ-F-002, REQ-F-016 to REQ-F-019 and the canonical YAML changes rest on it and are written so they can be undone if it reopens. |

**TD-276 check:** this feature adds a table and a migration. That does not contradict a parent architecture doc, because E07 has none. The council that issued `R-2026-12-28-03` included the architect and tech-director seats, and it sanctioned the migration explicitly (schema `37 -> 38`, "no storage beyond `step_runs`"). No extra Architect + Tech Director checkpoint is required.

## 1. Requirements

### 1.1 Scope

In scope: everything in `feature.md` §Design, delivered in two phases inside this one feature, as the feature's Split review and `R-2026-12-28-03` require.

- **Phase 1 — Route (PR 1):** classes, the `routing` config block, the workflow `class` field, the single resolver, `.model_class` with template helpers, the agy launcher, Claude reported-model and token parsing, the `step_runs` table (schema 38), pre-work fallback, `shark admin routes`, `--route`, and the Rider update.
- **Phase 2 — Trust (PR 2):** `independent_of`, the batched author query, model-family independence with `2A-degrade`, `--allow-same-model`, and reruns of failed review, QA and approval steps.

### 1.2 Functional requirements

Each requirement is tagged with its delivery phase (P1 or P2) and its trace.

#### Classes and routes

- **REQ-F-001 (P1)** — A zero-dependency leaf package `internal/modelclass` defines the three classes `deep`, `balanced` and `fast`, an ordered list of all classes, and a validity check. `internal/sharkdata/validate_refs.go` validates roster `capability_profile` with this package instead of its private map. The D-008 comment stays: the roster grants no selection, claim, routing or status authority. *Trace: feature.md §Classes; R-2026-12-28-03 guardrail 1; deep-review F5.*
- **REQ-F-002 (P1)** — The shipped class lists are Claude only: `deep = [claude:opus]`, `balanced = [claude:sonnet]` and `fast = [claude:haiku]`. *Trace: R-2026-12-28-03 D1 (1A).*
- **REQ-F-003 (P1)** — A route is `<launcher>:<model>`. The launcher is one of `claude`, `codex` or `agy`. The model is 1–128 characters with no whitespace, no NUL byte and no `:`. A bare launcher name (for example `claude`) means that launcher's default model, and only legacy steps without a model produce one. Any other string that is not a valid class is rejected with an error that names it. *Trace: feature.md §Project config.*

#### Workflow step fields

- **REQ-F-004 (P1)** — A route-based workflow step may set `class`. A step that sets `class` and also sets `provider` or `model` fails workflow validation, and the error names the step. An unknown class name fails validation. `provider` and `model` alone keep loading and routing exactly as today. `effort` is independent of `class` and is passed through unchanged. *Trace: feature.md §Workflow steps; deep-review F7 ("rejection of class together with model").*
- **REQ-F-005 (P1)** — Every shipped `spawn_agent` and `check_or_resume` step that pins `provider: anthropic` + `model` is rewritten to `class`: `opus` becomes `deep`, `sonnet` becomes `balanced` and `haiku` becomes `fast`. `effort` values stay as they are, so `CC-056` is preserved. The two `question` steps, which pin neither field, are not changed. §2.7 holds the golden table. *Trace: feature.md §Workflow steps; R-2026-12-28-03 D2 and D4.*

#### Project config

- **REQ-F-006 (P1)** — `.sharkconfig.json` accepts an optional `routing` object with two optional members:
  - `classes` maps a class to an ordered list of 1–8 routes. A project list replaces the shipped list for that class. Lists are never merged.
  - `steps` maps `<entity>.<step>` to a class or a route.
  
  It is invalid to use an unknown class key, an empty list, a list longer than 8, a duplicate route within one list, a malformed route, an unknown launcher, a malformed step key, or a value of the wrong JSON type. *Trace: feature.md §Project config.*
- **REQ-F-007 (P1)** — An invalid `routing` block makes every command that resolves a route fail before any claim or dispatch, with a message that names the offending path (for example `routing.classes.deep[1]`). Those commands are `shark next`, `shark run`, `shark claim --route` and `shark admin routes`. Commands that do not resolve routes keep working, so a broken block can still be edited with `shark admin config`. *Trace: CLAUDE.md Rule 12 (fail loud); see TD-03.*
- **REQ-F-008 (P1)** — `shark admin routes` reports a `routing.steps` key that names no step in the loaded workflows as an error and exits non-zero. Dispatch commands ignore such a key. *Trace: CLAUDE.md Rule 12.*

#### Resolver

- **REQ-F-009 (P1)** — Every caller chooses routes through one resolver (TD-02). Precedence is "first match wins":
  1. `--route <class|route>`, which applies to the next worker step only
  2. `routing.steps["<entity>.<step>"]`
  3. the workflow step: its `class`, otherwise its legacy `provider`/`model` as a single route, otherwise the default launcher with no model
  
  A class expands to the project list, or to the shipped list when the project has none. The decision records:
  - the class (empty for a direct route)
  - the source: `flag`, `config_step` or `workflow_step`
  - where the list came from: `shipped` or `project`
  - the ordered candidates and the chosen route
  - the remaining fallback routes
  - every skipped route, with its reason
  
  *Trace: feature.md §Choosing the route; deep-review F7 (`--route` precedence).*
- **REQ-F-010 (P1)** — A candidate is usable when its launcher's dispatcher passes local preflight for that model and effort (`DispatchPreflighter.Preflight` in `internal/runner/dispatcher.go`). The resolver picks the first usable candidate. Read-only callers (`shark next`, `shark plan` through `resolveNext`, and `shark admin routes`) never block on missing CLIs. When no candidate is usable they return the first candidate and a `missing_cli` notice. `shark run` fails before claiming when no candidate is usable, and the error names every candidate and its missing CLI. *Trace: feature.md §Choosing the route; see TD-06.*
- **REQ-F-011 (P1)** — The resolver runs before the prompt is rendered. Template vars always contain the key `model_class`, set to the decision's class, or `""` for a direct route or a non-dispatch action. Templates get the helpers `isDeep`, `isBalanced`, `isFast` and `isAgy`, which follow the `isClaude` and `isCodex` pattern. Shipped prompts render byte-for-byte as before. *Trace: feature.md §Choosing the route ("so it can see the class"); R-2026-12-28-03 guardrail (".model_class + isAgy/class helpers"); E07-F47 §3.*
- **REQ-F-012 (P1)** — `shark admin routes` lists every dispatch step of every loaded workflow. For each step it shows:
  - the class
  - the chosen route
  - the source
  - the candidates
  - any missing CLIs
  - `independent_of` (from P2)
  
  It supports `--json`, starts no model, opens no claim, and writes nothing. *Trace: feature.md §Choosing the route.*

#### Launchers and fallback

- **REQ-F-013 (P1)** — An `agy` launcher runs `agy -p <instruction> --output-format json`, plus `--model <model>` and `--effort <effort>` when set. It decodes the final result text into the worker reply under the same strict rules as Claude's envelope decoder, so prose before or around a `gate_result_v1` envelope is never accepted as the envelope. It is registered under dispatcher key `agy`. `claude` and `codex` become dispatcher keys too, next to the existing `""`, `anthropic` and `openai` keys. *Trace: feature.md §agy launcher.*
- **REQ-F-014 (P1)** — Each launcher has a pure failure classifier. It returns one failure class (`missing_cli`, `rejected_model`, `auth_required`, `quota_exhausted`, `invalid_output` or `unrecognized`) and an output-token count that may be unknown. A failure counts as **pre-work** only when the class is one of the first four and the output-token count is known to be zero. A classifier reports zero tokens only when the CLI output states zero, or when the recognized error is one the CLI emits before any model turn, proven by a saved real fixture. Examples are agy exit 3 with its JSON quota error, agy exit 1 for an unknown model or an unsupported effort, Claude's usage-limit envelope, and Codex's startup quota error. Every other failure is **partway**. *Trace: feature.md §Fallback ("Before any work" paragraph).*
- **REQ-F-015 (P1)** — `shark run` applies this fallback table within one step:

  | Outcome of an attempt | Action |
  |---|---|
  | Pre-work failure | Record it and try the next candidate in the decision order |
  | Partway failure on any step | Stop the run with the existing dispatch failure path (outcome `failed`, entity status unchanged, lease released). Start no other route (P2 adds the REQ-F-020 exception) |
  | Admitted result, any verdict including `fail` and `blocked` | Accept it. Never try another route |
  | All candidates pre-work failed | Stop the run with the dispatch failure path. The error lists every attempted route and its failure class |

  Each route is tried at most once per step invocation. All attempts inside one step count as one dispatch against `--once` and the dispatch budget. *Trace: feature.md §Fallback; deep-review F7 ("a route tried once per step").*

#### Provenance (`step_runs`)

- **REQ-F-016 (P1)** — Schema version goes from 37 to 38 and adds the `step_runs` table (§2.3). Fresh and upgraded databases must be identical on local SQLite and on Turso/`sqld`. *Trace: feature.md §Recording who did the work; R-2026-12-28-03 guardrail (schema `37 -> 38`); deep-review F2.*
- **REQ-F-017 (P1)** — `shark run` inserts one `step_runs` row before each dispatch attempt and closes it according to §1.3. When the insert fails, the stage fails before dispatch. When closing a row fails, a warning goes to stderr and the stage outcome does not change. The model recorded for Claude is the one its JSON envelope reports (TD-07). Otherwise it is the requested model. Claude's output-token count is recorded when present. *Trace: feature.md §Recording who did the work.*
- **REQ-F-018 (P1)** — `shark claim <key> --route <class|route>` records a host-dispatched worker:
  - It inserts a row with `recorded_by = claim`, the step set to the entity's current status, and the claim's session id.
  - When the route equals the resolver's chosen route or one of its fallback routes, the row takes the decision's class, source and (from P2) independence.
  - Otherwise the route is treated as an explicit `--route` override.
  - `shark release --session <id>` closes the open claim-recorded rows of that session. The reserved outcome `route_unavailable` closes them as `prework_failed`. Any other outcome closes them as `succeeded`.
  - `--harness-model` stays a host label and never feeds `step_runs`.
  
  *Trace: feature.md §Rider; Check 11.*
- **REQ-F-019 (P1)** — `shark next --json` adds these fields to `NextResponse`, all `omitempty`:
  - `launcher` and `model_class`
  - `route`
  - `route_source`
  - `fallback_routes`, an ordered string list
  - `route_notice`
  - `independence` (P2)
  - `route_block` (P2), an object with `reason` and `detail`
  
  `provider`, `model` and `effort` keep their meaning. `provider` uses the provider vocabulary: `claude -> anthropic`, `codex -> openai`, `agy -> agy`. *Trace: feature.md §Rider; X-11 (additive dispatch response).*

#### Independence (Phase 2)

- **REQ-F-020 (P2)** — Failed reviews can be rerun on the next route. A step is rerunnable when it declares `independent_of` or its `phase` is `qa`. When a rerunnable step fails partway, the next candidate runs if all of these hold:
  - the working tree outside the Shark run directory is unchanged since the attempt started
  - no gate result was persisted for the attempt (REQ-F-021)
  - candidates remain
  
  Otherwise the run stops as in REQ-F-015. *Trace: feature.md §Fallback row 2; deep-review F7 ("a partway rerun of a review step").*
- **REQ-F-021 (P2)** — The rerun never relaunches a step whose gate result is already persisted but not yet ingested. That case stops the run and is left to `B120`'s replay design. *Trace: R-2026-12-28-01; research-report Finding 7.2.*
- **REQ-F-022 (P2)** — A step may declare `independent_of`, a list of `<entity>.<step>` references. Workflow validation checks the syntax and the entity level. The multi-level load checks that every referenced step exists. The shipped declarations are:

  | Step | `independent_of` |
  |---|---|
  | `feature.task_review` | `feature.test_planning`, `feature.task_generation` |
  | `feature.code_review` | `task.development` |
  | `feature.approval` | `task.development` |
  | `bug.code_review` | `bug.development` |
  | `change.code_review` | `change.development` |
  | `epic.feature_review` | `epic.decomposition` |
  | `epic.integration_review` | `task.development` |

  Workflow copies without the field get routing but no check (`independence = not_required`). *Trace: feature.md §Independence; R-2026-12-28-03 D2.*
- **REQ-F-023 (P2)** — The authors of the referenced work come from **one** SQL query over `step_runs`. It covers the entity and everything under it: a feature's tasks, and an epic's features and their tasks. It matches the canonical uppercase `entity_key` exactly, uses the `(entity_type, entity_key, step)` index, and makes no per-child queries. Every row except `prework_failed` counts as work, including rework and rows still `running`. *Trace: feature.md §Independence; R-2026-12-28-03 guardrail (TD-299).*
- **REQ-F-024 (P2)** — Models are compared by family through one small table (`internal/routing/family.go`):
  - a Claude tier alias or a full Claude ID maps to `claude-<tier>` for `opus`, `sonnet`, `haiku` and `fable`, so `opus`, `claude-opus-5-5` and `claude-opus-4-5-20250929` all map to `claude-opus`
  - any other model maps to its lowercase name with a trailing effort suffix (`-none`, `-low`, `-medium`, `-high`, `-xhigh`, `-max`) removed
  - an empty model has an unknown family
  
  An author's family comes from `reported_model` when it is set, otherwise from `requested_model`. *Trace: feature.md §Independence ("compared by family"); R-2026-12-28-03 D2/D3.*
- **REQ-F-025 (P2)** — The independence filter runs before the availability filter (§1.4 holds the decision table).
  - **Enforcement is strict** when any of these hold: there are two or more candidates, the source is `flag`, or the candidate list came from project config (`routing.steps`, or a project `routing.classes` entry for the class).
  - **Strict:** drop every candidate whose family matches an author's family. When none remain, `shark run` stops before claiming with RunResult outcome `paused` and an error that names the author families and the dropped routes. `shark next` returns `action: pause` with `route_block.reason = no_independent_route`.
  - **Not strict** (a single shipped candidate): a colliding candidate still runs, `independence` is recorded as `unverified_single_route`, and `route_notice` reads `independence unverified (single-route config)`.
  - **Unknown family:** when the author's family or the chosen candidate's family is unknown, the step runs and records `unverified_unknown_model`.
  
  *Trace: R-2026-12-28-03 D2 runtime rule; see TD-09 for the reading of "non-stock".*
- **REQ-F-026 (P2)** — `--allow-same-model "<reason>"` works on `shark next`, `shark run` and `shark claim` and requires `--route`, otherwise it is a usage error. The reason must be 1–500 bytes of valid UTF-8 with no NUL. With the flag, a colliding `--route` route runs, `independence = overridden` is recorded, and the reason is stored in `step_runs.override_reason`. *Trace: feature.md §Independence; deep-review F7 ("the --allow-same-model reason").*

#### Rider

- **REQ-F-027 (P1)** — `skills/shark-rider/verbs/run.md` and `skills/shark-rider/context/host-adapter-contract.md` drop the "Codex fallback" branch, the hand-written provider rule and the instruction to write route-metadata notes. They now say:
  - **Host-native subagent (Branch A):** used only when `response.launcher` is the host's own CLI. Claim with `--route {response.route}`. On a host-observed pre-work failure, release with `--outcome route_unavailable` and continue with the next entry of `response.fallback_routes`, passed as `--route`.
  - **Any other launcher (Branch B):** `shark run --once`, which does its own fallback.
  - **Verification steps:** use Branch B unless the host's own CLI is `response.launcher`.
  
  Every edited passage is host-neutral, so Claude-only variables such as `$CLAUDE_SID` are replaced with a host session identity placeholder. agy appears only as a dispatched worker CLI and not as a host adapter, because host-adapter conformance belongs to `E38-F10`. *Trace: feature.md §Rider; R-2026-12-28-03 guardrail (host-portable for E07-F48).*

### 1.3 Closed lifecycle table — `step_runs.result`

`step_runs.result` is behavior-bearing. It decides whether fallback proceeds (`prework_failed`), whether a row counts as authored work (everything but `prework_failed`), and whether a release closes a row.

| value | meaning | entry transitions | exit transitions | terminal/no-exit marker | invalid-transition list | failure/recovery behavior |
|---|---|---|---|---|---|---|
| `running` | Attempt started; worker may be doing work | Row insert by `shark run` (before dispatch) or by `shark claim --route` | → `succeeded`, → `prework_failed`, → `partway_failed` | **Not terminal** | → `running` (re-insert for the same attempt); any update not guarded by `result = 'running'` | Insert failure: stage fails before dispatch (no work without provenance). A row left `running` by a crash stays `running` forever and counts as authored work (conservative) |
| `succeeded` | Worker returned and the parent admitted its result (any verdict), or the host released its session with a non-`route_unavailable` outcome | `running` | none | **Terminal** | → any value | Update guarded by `WHERE id = ? AND result = 'running'`; zero rows affected is a no-op logged at debug level |
| `prework_failed` | Recognized pre-work failure with zero output tokens (REQ-F-014), or host release with `route_unavailable` | `running` | none | **Terminal** | → any value | Same guarded update. Never counts as authored work |
| `partway_failed` | Any other dispatch failure, invalid output, or unrecognized error | `running` | none | **Terminal** | → any value | Same guarded update. Counts as authored work. A P2 rerun inserts a **new** row for the next route; it never reopens this one |

### 1.4 Decision table — independence (P2)

| # | `independent_of` declared | Authors known | Strict (REQ-F-025) | Some candidate's family ≠ every author's family | `--allow-same-model` with colliding `--route` | Result |
|---|---|---|---|---|---|---|
| 1 | No | — | — | — | — | Route normally, `not_required` |
| 2 | Yes | None recorded, or any author family unknown | — | — | — | Drop candidates that match a known author family when strict. Run the first usable route, `unverified_unknown_model` |
| 3 | Yes | All known | Yes | Yes | — | Drop colliding candidates and run the first usable one, `verified` |
| 4 | Yes | All known | Yes | No | No | Pause with `no_independent_route`. No row is written |
| 5 | Yes | All known | Yes (flag) | No | Yes | Run the flag route, `overridden`, reason stored |
| 6 | Yes | All known | No (single shipped route) | No | — | Run it, `unverified_single_route`, notice emitted |
| 7 | Yes | All known | No | Yes | — | Run it, `verified` |

### 1.5 Non-functional requirements

- **REQ-NF-001 (performance):** route resolution adds no extra config file read, because the routing block parses from the already-loaded `Config.RawData`. Preflight runs at most once per candidate, and a class list holds at most 8 candidates. From P2, resolution adds exactly one SQL query, however many children the entity has, and a query-counting test proves it (AC-23).
- **REQ-NF-002 (security):** routes are validated before use (REQ-F-003). Models reach CLIs only as argv elements, never through a shell. Error text passes through the existing `routeDiagnosticText` redaction in `internal/cli/commands/run_leases.go`. agy, like Codex today, cannot receive `DefaultDisallowedTools`. The parent keeps sole authority over transitions through claims and session-verified result application, and this is an accepted, documented limitation.
- **REQ-NF-003 (compatibility):**
  - Workflow copies that pin `provider`/`model` load and dispatch exactly as before.
  - `NextResponse` changes are additive only.
  - The JSON field sets of `RunResult` and `StageLog` do not change (X-07).
  - `shark run --json` stdout stays a single `RunResult` (X-08).
  - With no `routing` block, every shipped step builds the same CLI command as before (AC-01).
- **REQ-NF-004 (observability):** route decisions and fallbacks go to stderr progress and to `slog` events. The existing `run.stage.dispatch` event gains `route`, `model_class`, `route_source` and `attempt` attributes, and a new `run.stage.route_fallback` event carries the failure class. Nothing is written to stdout.
- **REQ-NF-005 (testability):** every acceptance check passes without a live model account except AC-05b, which is a documented manual smoke run. Classifier and decoder tests use saved, redacted, real CLI output fixtures.
- **REQ-NF-006 (migration safety):** the v38 migration is forward-only and runs in one transaction through `txMigration`, like migrations 1–36.

### 1.6 Acceptance criteria

`Check n` refers to the acceptance table in `feature.md`. `F7` marks the additions from deep-review F7.

| AC | Phase | Criterion (testable) | Covers |
|---|---|---|---|
| AC-01 | P1 | With no `routing` block, resolving every shipped dispatch step gives exactly the §2.7 golden row (launcher, model, effort), and the CLI command string matches what the pre-change `provider`/`model` would have built | Check 1 (golden baseline) |
| AC-02 | P1 | Setting `routing.classes.balanced = ["codex:fixture-terra"]` changes every `balanced` step in §2.7 to that route and leaves `deep` and `fast` steps unchanged, with no workflow edit | Check 2 |
| AC-03 | P1 | A legacy workflow copy that pins `provider: anthropic, model: opus` on `feature.specification`, combined with `routing.steps["feature.specification"] = "agy:fixture-neon"`, resolves to `agy:fixture-neon` with source `config_step` | Check 3 |
| AC-04 | P1 | For the same entity, config and PATH, with at least one usable candidate, `shark next --json`, `shark run --dry-run` (stderr route line) and `shark admin routes --json` report the same route, class and source | Check 4 |
| AC-05a | P1 | `AgyDispatcher` tests over saved real agy JSON output decode (i) a legacy reply with narration before `RECOMMENDED OUTCOME:`, which the existing outcome parser accepts, and (ii) a `gate_result_v1` reply whose final result is exactly the envelope, which gate ingestion accepts. A result with prose around the envelope is rejected | Check 5 (hermetic) |
| AC-05b | P1 | A documented manual smoke run (test-plan) dispatches one legacy step and one `gate_result_v1` step through `agy` with `shark run --once`, and both advance the workflow | Check 5 (live) |
| AC-06 | P1 | With `balanced = ["claude:fixture-sonnet","codex:fixture-terra"]` and a fake Claude dispatcher that returns the saved usage-limit fixture, `shark run` dispatches Codex. `step_runs` holds two rows for the step: `prework_failed`/`quota_exhausted` for Claude and `succeeded` for Codex | Check 6 |
| AC-07 | P1 | A `task.development` attempt that fails with output tokens > 0, or with an unknown token count, ends the run `failed`, starts no second dispatcher, and leaves one `partway_failed` row | Check 7 (guarded from P1 because the fallback loop lands there) |
| AC-08 | P1 | An admitted `fail` verdict (legacy and `gate_result_v1`) with fallback routes left produces exactly one dispatch and a `succeeded` row | Check 8 |
| AC-09 | P2 | Fixture: task development rows authored by `claude:fixture-opus`. Feature approval candidates are `["claude:fixture-opus","agy:claude-opus-9-9","codex:fixture-sol"]`. Result: `codex:fixture-sol` is chosen, the two Opus-family routes are skipped with reason `same_family`, and the step records `verified` | Check 9 (fixture names) |
| AC-10 | P2 | With every candidate colliding under strict enforcement, `shark run` returns outcome `paused` naming the families, and `shark next` returns `route_block.reason = no_independent_route`. Rerunning with `--route claude:fixture-opus --allow-same-model "owner ok"` dispatches it and stores `overridden` and the reason | Check 10 |
| AC-11 | P1 | `shark claim KEY --route claude:sonnet --harness claude --harness-model opus` inserts a row with `requested_model = sonnet`, and `shark release --session` closes it as `succeeded` | Check 11 |
| AC-12 | P2 | A rerunnable step that fails partway with a clean tree reruns on the next candidate (two rows). The same failure after a file outside the run directory changed stops the run (one row) | F7 (partway review rerun) |
| AC-13 | P1 | An unrecognized dispatcher error, without a saved-fixture signature, produces `partway_failed`/`unrecognized` and no further attempt | F7 (unrecognized pauses) |
| AC-14 | P1 | With 3 candidates that all pre-work fail, each dispatcher is called exactly once and the run fails listing 3 attempts | F7 (once per route) |
| AC-15 | P1 | A workflow step that sets `class` together with `provider` or `model` fails `shark workflow validate` and workflow loading, and the error names the step. An unknown class fails too | F7 (class + model rejection) |
| AC-16 | P1 | For one step configured at all three levels, the resolution source is `flag`, then `config_step` once the flag is removed, then `workflow_step` once the config entry is removed | F7 (`--route` precedence) |
| AC-17 | P2 | When the referenced steps have no recorded rows, or only rows with an empty model, the review runs and records `unverified_unknown_model` | F7 (unknown author) |
| AC-18 | P2 | The `--allow-same-model` reason is persisted byte-exact. The flag without `--route` is a usage error | F7 (reason) |
| AC-19 | P1 | Schema 38: a fresh database and a v37 database upgraded to 38 have identical `step_runs` columns, indexes and cascade triggers, on SQLite and on `sqld`. Health shape checks pass. The exhaustiveness guards in `internal/db/v37_cutover_test.go` include `step_runs` | F7 (migration) |
| AC-20 | P1 | Rendered prompts of every shipped step are byte-identical to the pre-change golden prompts. `model_class` is present (possibly `""`) in vars for dispatch and non-dispatch actions. `{{if isDeep .model_class}}` renders without error when the class is `""` | REQ-F-011 |
| AC-21 | P1 | A malformed `routing` block makes `shark next`, `shark run` and `shark admin routes` fail with the offending path, while `shark list` and `shark admin config` still work | REQ-F-007 |
| AC-22 | P2 | Stock config: `feature.approval` after Sonnet-authored tasks runs on `claude:sonnet` with `unverified_single_route` and the notice text. The same scenario with `balanced = ["claude:sonnet","claude:sonnet-alt"]` (both Sonnet family) pauses | R-2026-12-28-03 D2 |
| AC-23 | P2 | Author lookup for an epic with 3 features × 20 tasks issues exactly one SQL statement | REQ-F-023 / TD-299 |
| AC-24 | P1 | The X-07 canary (`bench/scripts/canary-runsurface.sh`) and the X-08 stdout-purity tests (`tests/contracts/e40_i03_liveness_contract_test.go#TC-002`, `internal/cli/commands/run_stdout_purity_test.go`) pass unchanged | X-07, X-08 |
| AC-25 | P1 | The Rider docs contain no "Codex fallback" branch, no `$CLAUDE_SID` in edited passages, and name `--route`, `fallback_routes` and `route_unavailable`. The Rider contract tests pass | REQ-F-027 |
| AC-26 | P1 | Roster validation accepts `deep`/`balanced`/`fast` through `internal/modelclass` and still rejects other profiles. The D-008 sentence stays in `validate_refs.go` | REQ-F-001 |
| AC-27 | P1 | A bug `gate_result_v1` step on Claude keeps `--output-format text` and records `requested_model` with an empty `reported_model` | TD-08 |

### 1.7 Out of scope

- Prompt text per class, which belongs to `E07-F47`. This feature provides only the `.model_class` seam.
- `shark admin rider` packaging (`E07-F48` / `E38-F13`) and agy host-adapter conformance (`providers/antigravity.md`, `E38-F10`).
- agy models in the shipped class lists. Owner decision 1 is settled as 1A, and agy is configured per project.
- Moving the `CC-056` review gates off Sonnet. The 2B option is rejected.
- Copilot launcher, routing catalog files, digests, signed receipts, attempt journals, recovery states and any storage beyond `step_runs` (`R-2026-12-21-01`).
- Effort overrides in `routing`. `effort` stays a workflow-step setting.
- `B120` (gate replay) and `B121` (squash-merge detection).
- Per-step report-path declarations. The rerun guard (REQ-F-020) treats only the Shark run directory as the step's own output.
- Changing `work_sessions` or sprint analytics.
- Fields in `RunResult` or `StageLog`.

## 2. Architecture

### 2.1 Design summary

```mermaid
flowchart LR
  CFG[".sharkconfig.json routing"] --> RS["services.RouteService"]
  WF["workflow step: class or provider/model, independent_of"] --> RS
  FLAG["--route / --allow-same-model"] --> RS
  SR[("step_runs authors (P2)")] --> RS
  RS --> RES["routing.Resolve (pure)"]
  RES --> DEC["Decision: class, source, candidates, chosen, fallbacks, independence, block"]
  DEC --> NEXT["shark next / plan"]
  DEC --> RUN["shark run: pre-claim + controller"]
  DEC --> ADM["shark admin routes"]
  DEC --> CLM["shark claim --route"]
  RUN --> DSP["claude / codex / agy dispatchers"]
  RUN --> SRW[("step_runs rows")]
  CLM --> SRW
```

```mermaid
sequenceDiagram
  participant C as RunController
  participant R as RouteService
  participant D as Dispatcher
  participant S as step_runs
  C->>R: Resolve(entity, step, action, override)
  R-->>C: Decision (class, candidates)
  C->>C: vars.model_class, render prompt once
  loop each candidate, at most once
    C->>S: insert running
    C->>D: Dispatch
    alt pre-work failure
      C->>S: prework_failed
    else partway failure
      C->>S: partway_failed
      Note over C: P2: rerun only if rerunnable and tree clean, otherwise stop
    else result admitted
      C->>S: succeeded
    end
  end
```

The class is resolved once per step, and every candidate in a class list shares that class, so the prompt is rendered once and reused for every fallback attempt.

### 2.2 Component changes

**New files**

| Path | Phase | Purpose |
|---|---|---|
| `internal/modelclass/modelclass.go` | P1 | Class constants, ordered list, validity check. Imports stdlib only. Follows the leaf pattern of `internal/entitytype/workflow.go` and `internal/gateresult/role.go` |
| `internal/routing/route.go` | P1 | Launcher constants (`claude`, `codex`, `agy`), the `Route` value (launcher, model), parsing of a route or a class target (REQ-F-003), the canonical string form, and the provider↔launcher mapping (`anthropic`/`""`/`claude` → `claude`; `openai`/`codex` → `codex`; `agy` → `agy`; and the reverse mapping for display) |
| `internal/routing/config.go` | P1 | The `Config` value (classes, steps) and its validation (REQ-F-006). Pure, with no file I/O |
| `internal/routing/shipped.go` | P1 | Shipped class lists (REQ-F-002) |
| `internal/routing/resolve.go` | P1 | The pure resolver (§2.4.4). Imports `internal/modelclass` and stdlib only |
| `internal/routing/failure.go` | P1 | Failure-class constants shared by runner, services and repository |
| `internal/routing/family.go` | P2 | Family normalization table (REQ-F-024) |
| `internal/routing/independence.go` | P2 | Strictness and filtering (REQ-F-025, §1.4) |
| `internal/config/routing.go` | P1 | `(*Config).Routing() (*routing.Config, error)` parses `RawData["routing"]` on demand (TD-03) |
| `internal/models/step_run.go` | P1 | `StepRun` domain struct and the result, independence and recorded-by constants |
| `internal/repository/steprun/repository.go` | P1/P2 | Insert, guarded finish, finish-by-session (P1), and the batched author query (P2). Follows `internal/repository/worksession/repository.go` |
| `internal/services/route_service.go` | P1/P2 | `RouteService`: builds resolver input from the action, config, override and usability closure; applies a decision to a `PopulatedAction`; records attempts; supplies authors (P2) |
| `internal/db/migration_v38_step_runs.go` | P1 | The v38 migration (§2.3) |
| `internal/runner/agy_dispatcher.go` | P1 | `AgyDispatcher` (`AgentDispatcher` + `DispatchPreflighter`). Mirrors `internal/runner/codex_dispatcher.go`: injectable `cmdFactory` and `lookPathFunc`, `joinCommand`, `execAndCapture` |
| `internal/runner/agy_envelope.go` | P1 | Strict decoder for agy JSON output. Mirrors `internal/runner/claude_envelope.go` |
| `internal/runner/launcher_failure.go` | P1 | `ClassifyClaude`, `ClassifyCodex` and `ClassifyAgy`: pure functions of `(*DispatchResult, error)` |
| `internal/runner/controller_route.go` | P1/P2 | Fallback loop (P1) and rerun guard (P2), called from `handleSpawnAgent` |
| `internal/runner/testdata/launchers/{claude,codex,agy}/` | P1 | Saved, redacted, real CLI outputs: success envelopes, quota, unknown model, unsupported effort, auth |
| `internal/cli/commands/admin_routes.go` | P1 | `shark admin routes` |

**Modified files**

| Path | Phase | Change |
|---|---|---|
| `internal/config/workflow/schema.go` | P1/P2 | `Step` gains `Class` (P1) and `IndependentOf` (P2), with JSON tags `class` and `independent_of` |
| `internal/config/workflow/steps.go` | P1/P2 | `buildWorkflowMapsFromSteps` copies `Class` and `IndependentOf` into `action.OrchestratorAction` |
| `internal/config/workflow/validator.go` | P1/P2 | `validateRouteBased` rejects `class` together with `provider`/`model` and rejects unknown classes (P1). It checks `independent_of` syntax and levels (P2) |
| `internal/config/workflow/multilevel.go` | P2 | After all levels load, check that every `independent_of` target step exists |
| `internal/config/action/orchestrator.go` | P1/P2 | `OrchestratorAction` gains `Class` and `IndependentOf`. `ToPopulatedAction` copies them. `Validate` rejects class together with provider/model |
| `internal/config/action/service.go` | P1/P2 | `PopulatedAction` gains `Class` and `IndependentOf` (`omitempty`) |
| `internal/sharkdata/validate_refs.go` | P1 | Replace `sharkAttackValidCapabilityProfiles` with `modelclass.IsValid` and keep the D-008 comment |
| `internal/sharkdata/default_data/workflow/{bug,change,epic,feature,sprint,task,tech-debt}.yaml` | P1/P2 | `provider`+`model` → `class` (P1, §2.7). `independent_of` on 7 steps (P2, REQ-F-022) |
| `internal/templates/orchestrator_funcs.go` | P1 | Add `isDeep`, `isBalanced`, `isFast` and `isAgy`, next to `isClaude`/`isCodex` |
| `internal/runner/dispatcher.go` | P1 | `DispatchResult` gains unexported-to-JSON fields `ReportedModel` and `OutputTokens` (pointer, nil means unknown). The struct is not serialized into `RunResult` |
| `internal/runner/claude_envelope.go` | P1 | `readClaudeFields` also captures `usage.output_tokens` and `modelUsage`. A lenient read-only extraction from error envelopes feeds `ClassifyClaude` without relaxing the success decoder |
| `internal/runner/claude_dispatcher.go` | P1 | `captureClaude` fills `ReportedModel` and `OutputTokens`. Bug `gate_result_v1` text mode is unchanged (TD-08) |
| `internal/runner/controller.go` | P1/P2 | `RunControllerDeps` gains `Router` (consumer-side interface over `RouteService`). `RunOptions` gains `RouteOverride` (P1) and `AllowSameModel` (P2) |
| `internal/runner/controller_run.go` | P1 | `stageVars`/`stageAction`: read the unpopulated action, resolve, set `vars["model_class"]`, then populate. The override is consumed by the first spawn stage and not forwarded to later stages or cascade children |
| `internal/runner/controller_spawn.go` | P1 | `prepareDispatch` selects the dispatcher by the chosen launcher and sets `Model` from the route. `handleSpawnAgent` calls the `controller_route.go` loop |
| `internal/runner/controller_support.go` | P1 | `selectDispatcher` accepts launcher keys. Error text unchanged |
| `internal/runner/logging.go` | P1 | Extra `run.stage.dispatch` attributes and the `run.stage.route_fallback` event (REQ-NF-004) |
| `internal/cli/commands/run_session_prepare.go` | P1 | `defaultDispatchers()` registers `claude`, `codex` and `agy`, and wires `Router` into `controllerDeps` |
| `internal/cli/commands/run_leases.go` | P1/P2 | `preflightActionRouteBeforeClaim` resolves through `RouteService` with the same usability closure. It fails before claim with no usable route (P1) and returns a route block as a pause (P2) |
| `internal/cli/commands/run.go` | P1/P2 | Flags `--route` (P1) and `--allow-same-model` (P2). Stderr progress prints the chosen route |
| `internal/cli/commands/next.go`, `next_resolve.go`, `next_action.go` | P1/P2 | Flags, `NextResponse` fields (REQ-F-019), resolve-before-render in `populateNextAction`, and route application in the wire-action fill |
| `internal/cli/commands/claim.go` | P1/P2 | `shark claim --route` (P1) and `--allow-same-model` (P2) |
| `internal/services/claim_service.go` | P1 | A release hook (same pattern as `SetSessionLog`) that closes claim-recorded `running` rows of the released session (REQ-F-018) |
| `internal/cli/commands/admin.go` | P1 | List `routes` in the `adminCmd` Long text |
| `internal/cli/commands/workflow_validate_actions.go` | P1 | A dispatch action with `class` and no `provider` is valid. The warning fires only when both are empty |
| `internal/cli/commands/workflow_show_action.go` | P1 | Print `Class:` when set |
| `internal/db/db.go` | P1 | `CurrentSchemaVersion = 38` |
| `internal/db/migrations.go` | P1 | Append `{38, "step_runs", txMigration(...)}` and update the "through CurrentSchemaVersion" comment |
| `internal/db/baseline_tables.go` | P1 | `step_runs` DDL and indexes in the fresh baseline |
| `internal/db/baseline_triggers.go` | P1 | Add `{"step_runs", "", false, true}` to `cascadeTargetTemplates` (TD-05) |
| `internal/db/health_table_shapes.go` | P1 | `step_runs` column signature |
| `skills/shark-rider/verbs/run.md`, `skills/shark-rider/context/host-adapter-contract.md` | P1 | REQ-F-027 |
| Docs: `docs/cli-reference/configuration.md`, `docs/cli-reference/workflow-configuration.md`, `docs/cli-reference/core-commands.md`, `docs/cli-reference/setup-commands.md`, `docs/cli-reference/json-api-fields.md`, `docs/architecture/shark-dispatch-prompt-assembly.md`, `.claude/rules/database/schema.md` | P1/P2 | Document `routing`, `class`, `independent_of`, the flags, `shark admin routes`, the `NextResponse` fields and `step_runs` |

**Tests that pin today's behavior and must change with it:**
- `internal/config/workflow/canonical_provider_test.go`: `assertDispatchActionsSetProvider` asserts that every dispatch step resolves to a route. `TestCanonicalVerificationStepsUseClaude` resolves the 6 gates and asserts `anthropic`/`sonnet`/`high`, as `R-2026-12-28-03` requires.
- `internal/runner/rework_matrix_test.go` and `rework_routes_test.go`: `reworkBaselineTuples` compares resolved tuples, so the tuple values stay the same.
- `internal/cli/commands/next_golden_test.go` and `next_run_harness_parity_test.go`.
- `internal/db/v37_cutover_test.go` and `internal/db/dual_backend_sqld_test.go`.
- `internal/config/shark_rider_contract_test.go` and `internal/cli/commands/b075_lease_documentation_test.go`.

### 2.3 Data model — `step_runs` (schema 38)

| Column | Type | Null | Default | Notes |
|---|---|---|---|---|
| `id` | INTEGER PK AUTOINCREMENT | no | | |
| `entity_type` | TEXT | no | | `models.EntityType` value (`task`, `feature`, `epic`, `bug`, `change`, `tech_debt`, `sprint`, `question`), same spelling as `work_sessions` |
| `entity_key` | TEXT | no | | Canonical uppercase key. Queries match it exactly and never apply `UPPER()` (TD-299) |
| `step` | TEXT | no | | Workflow step (status) name |
| `attempt` | INTEGER | no | | 1-based within one step invocation |
| `launcher` | TEXT | no | | `claude`, `codex` or `agy`, validated in Go |
| `requested_model` | TEXT | no | `''` | `''` means the launcher's default model |
| `reported_model` | TEXT | no | `''` | Set from Claude's envelope (TD-07) |
| `model_class` | TEXT | no | `''` | `''` for direct routes |
| `route_source` | TEXT | no | | `flag`, `config_step` or `workflow_step` |
| `recorded_by` | TEXT | no | | `run` or `claim` |
| `session_id` | TEXT | no | `''` | Claim session |
| `run_id` | TEXT | no | `''` | `shark run` run id |
| `result` | TEXT | no | `'running'` | `CHECK(result IN ('running','succeeded','prework_failed','partway_failed'))`. §1.3 |
| `failure_class` | TEXT | no | `''` | REQ-F-014 classes, or `''` |
| `output_tokens` | INTEGER | yes | NULL | NULL means unknown |
| `independence` | TEXT | no | `'not_required'` | `not_required`, `verified`, `unverified_single_route`, `unverified_unknown_model` or `overridden`. Written once at insert. P1 always writes `not_required` |
| `override_reason` | TEXT | no | `''` | REQ-F-026 |
| `started_at` | TIMESTAMP | no | `CURRENT_TIMESTAMP` | |
| `ended_at` | TIMESTAMP | yes | NULL | Set on any terminal transition |

**Indexes**
- `idx_step_runs_entity_step` on `(entity_type, entity_key, step)`
- `idx_step_runs_running_session` on `(session_id) WHERE result = 'running'`, a partial index that follows the existing `idx_work_sessions_active`

**Migration v38**
- Creates the table and both indexes.
- Creates the `step_runs_cascade_delete_<entity>` triggers by filtering the generated cascade statements to the `step_runs` template. The rest of the baseline triggers are left alone.
- The fresh baseline gets the same DDL, so fresh and upgraded databases match.
- There is no backfill, because rows from before v38 do not exist. Missing history yields `unverified_unknown_model` (row 2 of §1.4).

### 2.4 Interface contracts

#### 2.4.1 `.sharkconfig.json` `routing`

| Path | Type | Rule |
|---|---|---|
| `routing` | object, optional | Unknown members are errors |
| `routing.classes` | object, optional | Keys: `deep`, `balanced` or `fast`. Values: 1–8 unique routes. Replaces the shipped list for that class |
| `routing.steps` | object, optional | Keys: `<entity>.<step>`, where the entity is normalized through `entitytype.NormalizeWorkflowLevel`. Values: a class or a route |

#### 2.4.2 Workflow step fields

| Field | Type | Rule |
|---|---|---|
| `class` | string | A `modelclass` value. Excludes `provider` and `model` |
| `independent_of` | list of strings (P2) | `<entity>.<step>`. The target must exist after the multi-level load |

#### 2.4.3 CLI

| Command | Addition |
|---|---|
| `shark next <key>` | `--route <class\|route>`, `--allow-same-model <reason>` (P2). `NextResponse` fields (REQ-F-019) |
| `shark run <key>` | `--route`, `--allow-same-model` (P2) |
| `shark claim <key>` | `--route`, `--allow-same-model` (P2) |
| `shark release <key>` | Reserved `--outcome route_unavailable` (REQ-F-018) |
| `shark admin routes` | New command with `--json`. JSON is an array of `{step, class, route, route_source, candidates[], missing_cli[], independent_of[], error}` |

All of these follow the flag, `--json` and error conventions in `.claude/rules/cli/commands.md`.

#### 2.4.4 Go seams (signatures described, not implemented)

- **`routing.Resolve(in Input) (Decision, error)`.** `Input` carries:
  - the entity level and step name
  - the step's class, provider, model, effort and independent_of
  - the parsed `*routing.Config`
  - the override target and the allow-same-model reason
  - a `Usable func(Route, effort string) error` closure
  - P2: the author list
  
  `Decision` carries the class, source, list origin, candidates, chosen route, fallback routes, skipped routes with reasons, independence, notice and a block. The function is pure and does no I/O.
- **`services.RouteService`:**
  - `Resolve(ctx, RouteRequest) (routing.Decision, error)` loads the config through `(*config.Config).Routing()` and authors through the repository (P2).
  - `Apply(*config.PopulatedAction, routing.Decision)` sets `Provider` and `Model` only when the decision differs from the step's own legacy pin. It leaves a legacy-pinned action untouched when the source is `workflow_step`.
  - `StartAttempt(ctx, models.StepRun) (int64, error)` and `FinishAttempt(ctx, id, result, failureClass, outputTokens *int, reportedModel string) error`.
  - `StartHostRun` and `FinishSession` for claim and release.
  
  Constructor injection follows `.claude/rules/services/service-design.md`.
- **`runner.StepRouter`** is the consumer-side interface in `internal/runner/controller.go` with the `RouteService` methods the controller uses. It is injected through `RunControllerDeps.Router`.
- **Classifiers:** `runner.ClassifyClaude|ClassifyCodex|ClassifyAgy(res *DispatchResult, err error) (routing.FailureClass, *int)`.

### 2.5 Key technical decisions

| ID | Decision | Rationale / pattern |
|---|---|---|
| TD-01 | `internal/modelclass` is a stdlib-only leaf package | It follows `internal/entitytype` and `internal/gateresult`, avoids import cycles, and keeps D-008 intact (`R-2026-12-28-03`). Resolves deep-review F5 |
| TD-02 | A pure resolver lives in `internal/routing` (imports `modelclass` and stdlib only). I/O stays in `services.RouteService`, and CLI wiring injects the usability closure built over runner dispatchers | `internal/runner` imports `internal/services`, so services cannot import runner. A pure resolver gives the single function that Check 4 needs and is table-testable. Follows "fat services, dumb repositories" (`.claude/rules/services/service-design.md`) |
| TD-03 | The routing block is parsed on demand from `Config.RawData`, not inside `Manager.Load()` | **Deviation** from the research suggestion. Failing inside `Load()` would break every command, including the one that edits config. Parsing on demand still fails loudly wherever routing is used (REQ-F-007) |
| TD-04 | `PopulatedAction.Provider` keeps the provider vocabulary (`anthropic`/`openai`/`agy`), and `NextResponse` adds `launcher` | Existing consumers read `provider == "anthropic"`: Rider Branch A, transcript file names, the benchmark `isCodexOrOpenAIProvider` check, and `slog`. Stock behavior stays byte-identical (AC-01) |
| TD-05 | `step_runs` joins the key-based cascade triggers | Same as `work_sessions` and `entity_claims`. Prevents stale rows from a deleted entity from affecting independence for a re-created key |
| TD-06 | Missing CLIs never block read-only commands | **Deviation** from strict Check 4 in one case only, when no candidate is usable. Otherwise `shark next` and `shark plan` would pause on machines without CLIs, including CI and the viewer host. `shark run`, which executes, fails before claiming |
| TD-07 | Claude's reported model is the `modelUsage` entry with the most output tokens. On a tie, or when absent, the requested model is used | Claude may use helper models inside one run. The main worker produces most output |
| TD-08 | Bug `gate_result_v1` Claude steps keep `--output-format text` | `claudeOutputFormat` exists so ingestion sees the raw envelope. Changing the transport is outside this feature. These steps record the requested model and an unknown token count, so their failures are partway unless a pre-execution signature matches |
| TD-09 | "Non-stock" in `R-2026-12-28-03` is read as "the candidate list came from project config or `--route`" | The council packet's option text says "multi-route / explicit cross-model config or `--route` is active". Non-material and reversible. Recorded here rather than as a Q### (§3) |
| TD-10 | Fallback lives inside `shark run` and Rider uses `--route`, with no host journal | `R-2026-12-21-01`. `step_runs` is a log, not a state machine |
| TD-11 | `RunResult` and `StageLog` keep their fields. Route data goes to `step_runs`, `slog` and stderr | The X-07 canary fails on any field-set change |
| TD-12 | Rerun eligibility comes from `independent_of` or `phase: qa`, plus a clean-tree check that reuses `internal/runner/review_status.go` (`untrackedOutsideRunner`, `filterReviewStatus`) | Deterministic and config-driven. A review that wrote a tracked report before failing stops, which is the safe reading of "anything less clear" |
| TD-13 | No agy permission flags. Only `-p`, `--output-format json`, `--model` and `--effort` are passed | feature.md records that `agy -p` ran a shell command and wrote a file without prompting (checked 2026-12-22). `--print-timeout` stays at its default of no limit |

### 2.6 Integration with existing code (caller paths)

- **`shark next`:** `runNext` → `resolveNextAction` → `populateNextAction` (`internal/cli/commands/next_resolve.go`).
  - `populateNextAction` gets `GetStatusAction`, calls `RouteService.Resolve`, sets `vars["model_class"]`, then calls `GetStatusActionPopulated`.
  - `next_action.go` applies the decision before it fills `resp.Provider`, `resp.Model` and the new fields.
  - A route block turns into `action: pause` in the same place the rework-stop pause is set.
- **`shark plan`:** goes through `resolveNext`, so it inherits next's behavior with no plan-specific change.
- **`shark run`:**
  - **Pre-claim:** `acquireRunLeaseForRunnableAction` → `preflightActionRouteBeforeClaim` (`internal/cli/commands/run_leases.go`). Its body becomes a `RouteService.Resolve` call. A block uses the existing pause path `runInvocation.pause` (`internal/cli/commands/run_session.go`), which sets `RunResult.Outcome = "paused"` and `Error`.
  - **Controller:** `runStage` → `stageVars` → `stageAction` → `handleAction` → `handleSpawnAgent` → `prepareDispatch` → `dispatchAgent` (`internal/runner/controller_run.go`, `controller_spawn.go`). The fallback loop wraps `dispatchAgent` and `admitDispatchResult`. `recordDispatchError` runs only once no attempt remains.
- **Cascade children:** go through `controllerDeps` (`internal/cli/commands/run_session_prepare.go`), so the router wiring is shared and cannot be forgotten in one controller.
- **Claim and release:** `claimCmd` → `ClaimService.Claim`, then `RouteService.StartHostRun` when `--route` is given. `ClaimService.Release` → release hook → `RouteService.FinishSession`.
- **Templates:** `orchestratorFuncs` in `internal/templates/orchestrator_funcs.go`. `model_class` is merged where `services.MergeResolvedHarness` merges the harness vars, keeping that function's unconditional-key invariant (`HarnessIdentity.Vars`, `internal/services/harness_service.go`).

**Dependency discovery record** (per `skills/quality/workflows/state-space-coverage.md`)

| Source | Considered | Included? | Rationale |
|---|---|---|---|
| I-## map | `E07-interaction-map.md` | Excluded | The file does not exist, so there are no I-## rows |
| X-## map | X-07, X-08, X-11 | Included | Same `shark run` result surface, same stdout, same keyed Rider dispatch response (§2.9) |
| X-## map | X-16 (`work_sessions` analytics) | Excluded | `work_sessions` is untouched, which TD-11 and §1.7 guarantee |
| X-## map | X-01 (E22 dispatchers reused by E38) | Excluded | Dispatcher interfaces are extended, not changed. E38 consumes `AgentDispatcher` unchanged |
| Production callers | `action.Provider`/`Model` readers in `next_action.go`, `run_leases.go`, `controller_spawn*.go`, `controller_support.go`, `controller_advance.go`, `controller_question.go`, `logging.go`, `liveness.go`, `workflow_show_action.go`, `plan.go` | Included | TD-04 keeps their vocabulary, and a routed action carries a provider value they already understand |
| Persistence readers | `step_runs` is new. `work_sessions` and `entity_claims` are unchanged | Included as new | Only `RouteService` and the repository read `step_runs` |
| Short-circuit logic | `admitDispatchResult`, gatepersist replay, `reworkHalted`, `bugStalled` | Included | Fallback runs before admission. A rerun checks for persisted gate results (REQ-F-021). Rework and stall checks run after the attempt loop, unchanged |
| Prior downstream obligations | E07-F47 (`.model_class` seam), E07-F48 (Rider portability), CC-055 (Claude-first), CC-056 (Sonnet gates) | Included | §2.8 |

### 2.7 Golden stock routes (AC-01)

With no `routing` block and the shipped classes, every row resolves with source `workflow_step` and list origin `shipped`. The effort column is unchanged from today, and an empty effort means none is passed.

| Step | Class | Route | Effort |
|---|---|---|---|
| bug.research | fast | claude:haiku | |
| bug.development | balanced | claude:sonnet | |
| bug.code_review | balanced | claude:sonnet | high |
| bug.qa | balanced | claude:sonnet | |
| change.research | fast | claude:haiku | |
| change.development | balanced | claude:sonnet | |
| change.code_review | balanced | claude:sonnet | high |
| change.qa | balanced | claude:sonnet | |
| epic.assessment | fast | claude:haiku | low |
| epic.research | balanced | claude:sonnet | |
| epic.refinement | deep | claude:opus | high |
| epic.design | deep | claude:opus | high |
| epic.decomposition | balanced | claude:sonnet | |
| epic.feature_review | balanced | claude:sonnet | high |
| epic.integration_review | balanced | claude:sonnet | high |
| feature.assessment | fast | claude:haiku | low |
| feature.research | balanced | claude:sonnet | |
| feature.specification | deep | claude:opus | high |
| feature.test_planning | balanced | claude:sonnet | |
| feature.task_generation | balanced | claude:sonnet | |
| feature.task_review | balanced | claude:sonnet | high |
| feature.qa | balanced | claude:sonnet | high |
| feature.code_review | balanced | claude:sonnet | xhigh |
| feature.approval | balanced | claude:sonnet | high |
| sprint.planning | balanced | claude:sonnet | |
| sprint.active | balanced | claude:sonnet | |
| sprint.closing | balanced | claude:sonnet | |
| task.development | balanced | claude:sonnet | high |
| tech-debt.research | fast | claude:haiku | |
| tech-debt.triaged | balanced | claude:sonnet | |
| tech-debt.in_progress (check_or_resume) | balanced | claude:sonnet | |
| question.open | — | claude (default model) | |
| question.answering | — | claude (default model) | |

The `NextResponse` `provider` value for every Claude row stays `anthropic` (TD-04). The independence table in feature.md (§Independence, "With the shipped models") predates `CC-056` and is superseded. With stock config, all 7 declared reviews compare Sonnet with Sonnet, so they take row 6 of §1.4.

### 2.8 Cross-feature interactions

The parent epic has no `E07-interaction-map.md`, so this feature produces and consumes **no I-## rows**, and none are invented here. The seams with sibling features are recorded as obligations by name:

- **To E07-F47:** the vars key `model_class` is always present, and the helpers `isDeep`, `isBalanced`, `isFast` and `isAgy` exist (REQ-F-011, AC-20). E07-F47 §3 reads the class "from the route E07-F46 chose".
- **To E07-F48:** the Rider passages edited here are host-neutral (REQ-F-027, AC-25).

If E07 ever gets an interaction map, these two seams are its first candidate rows. A follow-up note on that is in §3.

### 2.9 Cross-epic integrations

This feature neither produces nor consumes any X-## row in `docs/product/cross-epic-integration-map.md`. Its owning-feature column names no E07 feature, and E07 has no `E07-cross-epic-map.md`. It changes code on three X-## surfaces, so it **validates** that each one does not regress:

- **Validates: X-07** — E22 `shark run` engine contract consumed by E40-F02.
  - **Contract / shape source:** E40 architecture "Run lifecycle and isolation contract" and "Metric collection and artifact schema"; E22-F08 RunController surface.
  - **Proof:** the `RunResult`/`StageLog` field set, transcript bytes and `--workdir` agent cwd are unchanged. Route data never enters these structs (TD-11).
  - **UX / CX handoff:** a v1 batch keeps failing with the changed field named, and this feature changes none of them.
  - **Test coverage:** `bench/scripts/canary-runsurface.sh` (E40 UAT-01, UAT-07 and the X-07 canary), plus AC-24.
- **Validates: X-08** — E40-F04 `shark run` observability without changing JSON stdout.
  - **Contract / shape source:** E40 architecture "Run liveness contract"; `internal/cli/commands/run.go` progress callback and ticker.
  - **Proof:** new route and fallback output goes to stderr and `slog` only.
  - **UX / CX handoff:** liveness gains a route line on stderr, and stdout stays one `RunResult`.
  - **Test coverage:** `tests/contracts/e40_i03_liveness_contract_test.go#TC-002` and `internal/cli/commands/run_stdout_purity_test.go` (E40 UAT-06), plus AC-24.
- **Validates: X-11** — E38-F07/F09 canonical host-side keyed loop reused by E40-F08.
  - **Contract / shape source:** E38-F07 and E38-F09 feature contracts; Shark Rider run procedure; E40 architecture "Lifecycle v2 controller boundary".
  - **Proof:** dispatch response, claim, unchanged prompt, heartbeat, semantic outcome, transition, release and prompt provenance are preserved. `NextResponse` changes are additive (REQ-F-019), the prompt bytes for stock steps are unchanged (AC-20), and the claim gains only an optional `--route`.
  - **UX / CX handoff:** Rider replaces hand-written fallback notes with `--route` and `step_runs`. The benchmark loop is unaffected.
  - **Test coverage:** AC-20, AC-25 and `internal/cli/commands/next_run_harness_parity_test.go`. E40 UAT-11 and UAT-12 remain E40's own coverage.

## 3. Durable unresolved decisions

None are material. Owner decisions 1–4 and the `CC-056` conflict are settled by `R-2026-12-28-03` (Q017, resolved). Non-material rationales recorded instead of Q### entries:

1. **agy models in classes:** deferred by ruling 1A until benchmarked rankings exist, which is that ruling's reopen trigger. Projects configure agy themselves.
2. **TD-09 "non-stock" reading:** an interpretation that follows the council packet's option text. If the council reads it differently, only `routing.Resolve` strictness changes.
3. **agy JSON field names:** an implementation discovery bounded by REQ-F-013's strict rule and pinned by the saved fixture in `internal/runner/testdata/launchers/agy/`. When agy output cannot be decoded strictly, the attempt fails as `invalid_output` and the run stops, which is safe.
4. **Missing E07 interaction and cross-epic maps:** E07 is a placeholder epic. Creating maps is outside this feature. §2.8 and §2.9 record the seams by name.

## 4. Delivery checkpoints

1. **PR 1 — Route:** REQ-F-001 to REQ-F-019 and REQ-F-027; AC-01 to AC-08, AC-11, AC-13 to AC-16, AC-19 to AC-21 and AC-24 to AC-27. The quality gate in `CLAUDE.md` must pass. `CC-055` is already merged (`120a90e8`).
2. **PR 2 — Trust:** REQ-F-020 to REQ-F-026; AC-09, AC-10, AC-12, AC-17, AC-18, AC-22 and AC-23. PR 2 starts only after PR 1 merges.

If any task needs storage beyond `step_runs`, a signature scheme or a new state machine, stop and ask the owner (`feature.md`, `R-2026-12-21-01`).
