---
type: progress-record
schema_version: 2
estate: brownfield
initiative_posture: modernize
product_design_scope: custom
brownfield_depth: comprehensive
architecture_state: observed
stack_summary: "Go 1.26.0 CLI & HTTP API (Cobra, SQLite/modernc.org/sqlite, Turso/libsql, OpenTelemetry, embedded shark-data)"
artifact_paths:
  brownfield_root: docs/brownfield-docs/
  cross_epic_map: docs/product/cross-epic-integration-map.md
last_refreshed: "2026-12-28"
---
# Project Progress

**Last updated:** 2026-12-28
**Updated by:** Shark-attack council (R-2026-12-28-01)

## Setup Checklist

<!-- DERIVED — regenerated after each project activity. Do not edit manually. -->
<!-- States: [x] complete, [~] partial or provisional, [ ] not started, [-] deferred/not applicable. -->

- [x] Local Shark configuration and store — observed (`.sharkconfig.json`, `shark-tasks.db`, `docs/plan/`)
- [x] Setup parameters (estate, posture, scope, depth, constraints) — confirmed (`estate: brownfield`, `initiative_posture: modernize`, `brownfield_depth: comprehensive`)
- [x] Brownfield analysis (`docs/brownfield-docs/`) — complete (10/10 areas, 41 documents, 25 Mermaid diagrams)
  - [x] Discovery & inventory (`project-overview.md`)
  - [x] Architecture (`architecture/*.md`)
  - [x] Code reference (`reference/*.md`)
  - [x] Behavior (`behavior/*.md`)
  - [x] Visual documentation (`diagrams/**/*.md`)
  - [x] Technical debt (`technical-debt/*.md`)
  - [x] Code quality (`analysis/*.md`)
  - [x] Migration readiness (`migration/*.md`)
  - [x] Specialized areas (`specialized/**/*.md`)
  - [x] Finalization (`README.md`, `technical-debt-report.md`)

## Constraints Register

| Constraint | Classification | Evidence Source | Owner |
|---|---|---|---|
| Existing `shark-tasks.db` is single source of truth; must never be deleted | Hard | `CLAUDE.md`, `.claude/rules/database-critical.md` | Maintainer |
| Existing `docs/architecture/` docs are stale; analysis must be verified directly from source code (carve-out: `docs/architecture/tech-stack.md` `## Quality Gate` refreshed 2026-12-28 and test-pinned `docs/architecture/coding-standards.md` `## Quality Limits`) | Hard | User confirmation (2026-12-20) | Brownfield analysis |
| Current Go + SQLite/Turso stack is observed baseline, not assumed permanent under `modernize` posture | Soft | `go.mod`, `verbs/brownfield-analysis.md` | Maintainer |

## Cross-epic integration map

- Present: [cross-epic-integration-map.md](./cross-epic-integration-map.md)
- Last updated: 2026-12-23
- Updater: E45 decomposition

## Decision log

| Date | Area | Decision |
|---|---|---|
| 2026-07-13 | Cross-epic integrations | Registered the global X-01 through X-05 rows for E38’s dispatch, workflow, sprint, observability, and Shark-data boundaries; mirrored them in E38-cross-epic-map.md. |
| 2026-07-30 | Cross-epic integrations | Added proposed X-06 for E39's Question lifecycle as E38-F09's future consumer contract; feature/activation ownership and consumer coverage are deferred to E39 decomposition. |
| 2026-08-05 | Cross-epic integrations | E40 design added X-07 (E22 `shark run` contract consumed by E40-F02, covered by a canary check), X-08 (E40-F04 extends `shark run` observability in the producer direction while preserving the stdout `RunResult` contract for existing E22 consumers), and proposed X-09 (E27-F15's unmerged usage decoder as Phase 2 G1's reuse candidate). X-07 and X-08 are assigned and mirrored in E40-cross-epic-map.md; X-09 remains `proposed` with owning feature and test coverage TBD, to be closed by Phase 2 decomposition or test planning. No E23 row was created: E40-F04's unconditional per-run log deliberately bypasses the observability config rather than extending E23's contract. |
| 2026-08-05 | Cross-epic integrations | E40 decomposition rework (post feature_review FAIL) named concrete feature-level ownership on both assigned E22 seams instead of an epic-wide audience: X-07's producer is E22-F08 "Simplify RunController to match architecture v2" — its title names RunController and its live tasks (`T-E22-F08-001/002/003`, `T-E22-F08-007`) touch the exact dispatch functions and worktree-isolation path that populate `RunResult`/`StageLog`. X-08 has no legitimate E22 consumer feature — `shark run --json` stdout consumers (skills, agents, CLI callers) are dispersed system-wide, not owned by any one E22 feature — so its activation owner is named as E40-F04 itself, self-accountable via its own UAT-06 stdout-preservation check, with a forward obligation recorded on E22-F08 to keep that assertion green when it next touches `controller.go`. Both maps updated verbatim-identically (E40-cross-epic-map.md and this file). |
| 2026-08-11 | Cross-epic integrations | E40 lifecycle v2 preserved X-07/X-08 as completed Phase 1 seams; assigned X-09 to E40-F06 with E40-F08 as runtime writer; and added X-10 (E36-F02 product-design action), X-11 (E38-F07/F09 keyed Rider loop), X-12 (E32-F04 canonical Shark-data identity), and X-13 (E39-F04 Question lifecycle). All new rows name E40 consumer ownership and UAT coverage; generic production changes remain under their producer epics. |
| 2026-08-30 | Cross-epic integrations | Added proposed X-14 for E34-F09 to E40: later benchmark comparison uses the I-05 canonical adoption identity and reconciled project-style configuration. Numbered X-14, not X-07, because X-07 is already assigned to E22↔E40's `shark run` contract. E40 coverage is deferred; E34 remains independent of benchmark completion. |
| 2026-12-20 | Brownfield analysis | Confirmed fresh comprehensive brownfield analysis (`estate: brownfield`, high confidence from `go.mod` + 693 Go source files + git history; `initiative_posture: modernize`; `brownfield_depth: comprehensive`) writing all 10 analysis areas to `docs/brownfield-docs/`. Existing `docs/architecture/` docs marked stale and excluded as authoritative sources; all findings verified directly from source code. |
| 2026-12-20 | Brownfield analysis | Completed comprehensive brownfield analysis (10/10 areas, 41 documents, 5,222 lines, 25 Mermaid diagrams, 0 broken links) under `docs/brownfield-docs/`. Identified 24 debt/security items (3 Critical, 8 High, 8 Medium, 5 Low) and produced a 7-wave modernization roadmap (`docs/brownfield-docs/migration/component-order.md`). |
| 2026-12-21 | S005 delivery & E41 retirement | Shipped Sprint `S005` (`TD-284..TD-288`, brownfield security & reliability cleanup + Go 1.26.0 dependency refresh) to `main` via PR `#336` (`ae1ebdef`). Officially cancelled `E41` unmerged (cold archive tag `archive/E41-c2099442`) as overengineered after verifying `main` already meets its core workflow, review, and E40 benchmarking goals; salvaged `SQLiteImmediateDSN` / `InitImmediateDB`, standalone Go `internal/runner` `Effort` forwarding, and `S006`/`E43–E45` planning docs via `TD-289`. |
| 2026-12-22 | Cross-epic integrations | E43 design added proposed `X-15` (E43 → E44: Schema v37 polymorphic integrity, `entity_history` consolidation, decomposed `internal/db/` + `internal/dbinit/`, unified backend/config loader, and `repoerr` repositories) and mirrored it in `E43-cross-epic-map.md`. Preserved `X-06`–`X-14` unchanged; `X-15` owning feature and test coverage pointers remain TBD pending E43/E44 decomposition and test planning. |
| 2026-12-22 | Cross-epic integrations | E43 decomposition created `E43-F01` through `E43-F04` and assigned `X-15` producer ownership to `E43-F01`, `E43-F02`, `E43-F03`, and `E43-F04` (producer coverage: E43 `uat-plan.md` UAT-01–UAT-06). Re-check verified live via `shark list E44` that `E44-F01`–`E44-F04` now exist in `draft` (with `E44-F01`, `E44-F02`, and `E44-F03` declaring `Consumes: X-15` and closure key `X-15-E44-persistence-consumer-contract-coverage`). Updated both `E43-cross-epic-map.md` and `docs/product/cross-epic-integration-map.md` identically to `Status: assigned` (with explicit staged-integration readiness metadata for `X-15`); consumer test coverage is deferred to `E44-F01`–`E44-F03` test planning under `X-15-E44-persistence-consumer-contract-coverage`. Also added `X-16` (`E43-F02` → shipped `E19-F04`, status `completed`) as `assigned` for widened multi-entity `entity_history` sprint analytics and live shipped-consumer re-verification. |
| 2026-12-22 | Cross-epic integrations | E43 Round 3 G1–G5 rework per TD-276 checkpoint (note `8621`, resume note `8622`) following Round 3 `feature_review` FAIL (note `8610`, findings `8611`–`8615`): added `X-17` (`E43-F01` → shipped `E07-F39` AC-5 `TC-5.1`–`TC-5.5` & `E27-F02`, dropping `E27-F09`) mirrored verbatim in `E43-cross-epic-map.md` and `docs/product/cross-epic-integration-map.md` for all 9 `models.ValidEntityTypes` (incl. `'sprint'`) in `viewer_task_relationships` (`'change'` → `change_cards`); aligned `X-16` phase-duration contract (`AnalyticsPhaseTimeRow`/`PhaseTime{Phase, AverageDays}`, phase-only grouping, Case 3a/3b split); and replaced `X-15`'s unbacked assessor verdict with factual Shark note provenance (`8594`, `8596`, `8601`, `8602`, `8610`–`8617`, `8621`, `8622`), `Pending Round 4 feature_review`, and `Planned` demonstrability. |
| 2026-12-22 | Cross-epic integrations | E43 Round 4 decomposition rework addressing `feature_review` FAIL (note `8623`, findings `8624`–`8626`): (8624) added exact `I-01`–`I-04` and `X-15`–`X-17` shared-contract shape-source citations across all four `E43-F01`–`E43-F04` `feature.md` files and Shark feature descriptions; (8625) added the omitted partial index `idx_task_history_rejection_reason` (`internal/db/db.go:2346`, `db_test.go:203,251`) to the retained v36 `task_history` baseline inventory across `architecture.md`, `uat-plan.md`, `E43-interaction-map.md`, and `E43-F01`; (8626) assigned `E43-F02` an explicit idempotent cutover reconciliation obligation (reusing `E43-F01`'s row-level backfill helper on `I-01`) for any intervening legacy `task_history` writes on already-v37 DBs and recorded that `E43-F01` is not released standalone ahead of `E43-F02`. Updated `E43-cross-epic-map.md` readiness status factually to `Pending Round 5 feature_review`. |
| 2026-12-23 | Cross-epic integrations | `E44` design & decomposition updated `X-15` (`E43 → E44`, consumer activation owners `E44-F01`–`E44-F03`, `E44 uat-plan.md UAT-01, UAT-02, UAT-03, UAT-05`, closure key `X-15-E44-persistence-consumer-contract-coverage`; `E43` PR #343 & #345 delivered on `main`) and added `X-18` (`E44 → E45 — Viewer SPA Modularization & Strict CSP`, producers `E44-F01` & `E44-F02`, shape source `E44 architecture.md §3.1, §3.2`, consumer deferred to `E45` decomposition because `E45` is `draft` with `0` features, closure key `X-18-E45-viewer-spa-consumer-coverage`). Mirrored identically in `E44-cross-epic-map.md` and `docs/product/cross-epic-integration-map.md`. |
| 2026-12-23 | Cross-epic integrations | `E44` (`E44-F01`–`E44-F04`) all `completed`. Closed `X-15-E44-persistence-consumer-contract-coverage` (`X-15` marked `covered` across `docs/product/cross-epic-integration-map.md` and `E44-cross-epic-map.md` via 6 dual-backend SQLite + `sqld 0.24.32` consumer contract tests with `0` skips). `X-18` producer seams (`E44-F01`, `E44-F02`) delivered & verified (`TestTC_I01_CLITypedExitSingletonsAndServerWiring`, `TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`); consumer coverage deferred to `E45` decomposition (`X-18-E45-viewer-spa-consumer-coverage`). |
| 2026-12-23 | Cross-epic integrations | `E45` design & decomposition assigned `X-18` (`E44 → E45`) consumer activation owners `E45-F01` and `E45-F02` (both `draft` under `E45`), with coverage planned under `E45 uat-plan.md UAT-01–UAT-04` (`internal/viewer/server/*_test.go`, `tests/contracts/e45_x18_consumer_test.go`, `tests/e2e/*.spec.js`; closure key `X-18-E45-viewer-spa-consumer-coverage`). Mirrored identically in `E45-cross-epic-map.md` and `docs/product/cross-epic-integration-map.md`. |
| 2026-12-24 | Cross-epic integrations | Closed `X-18-E45-viewer-spa-consumer-coverage` (`X-18` marked `covered` across `docs/product/cross-epic-integration-map.md`, `E45-cross-epic-map.md`, and `E44-cross-epic-map.md`). Verified via `E45-F01` (`completed`), `make test-viewer-e2e` (3/3 Playwright Chromium specs, `0` CSP violations / `console.error` / `pageerror` / off-origin requests), and `tests/contracts/e45_x18_consumer_test.go` (`TestX18_E45ViewerSPAConsumerCoverage`). |
| 2026-12-28 | Council ruling (`R-2026-12-28-01`) | Classified Dec 2026 bugs vs. bad UX, closed already-resolved `B122`/`B123`/`B125`, routed `B139` JSON-envelope UX doc to change card `CC-061`, defined minimal non-overengineered fixes for `shark-attack` (`B134`–`B137`, `B140`) and Go CLI/Viewer (`B138`, `B136` `plan.go:505`, `B129`, `B131`, `B141`), parked stale `S006`, and scoped 9-item (15-pt) Bug Sprint `S008` ([details](#r-2026-12-28-01)). |
| 2026-12-28 | Council ruling (`R-2026-12-28-02`) | Amended `R-2026-12-28-01` for `B140` (`Q016`): `E19-F08` (`REQ-F-006`) already allows multiple active sprints; lifted `B140`'s `0-Go-edits` limit strictly for non-behavioral stale single-active-sprint help/comment text and stale `shark idea promote` lines while keeping zero Go logic change ([details](#r-2026-12-28-02)). |
| 2026-12-28 | Council ruling (`R-2026-12-28-03`) | Resolved `E07-F46` Owner Decisions 1–4, `CC-056` conflict, and Note `9964`/seam guardrails (`Q017`): `1A` Claude-only defaults, `2A-degrade` preserving `CC-056` with `independent_of` in YAML + single-route warning, `4A` Sonnet default builds, `internal/modelclass` leaf package keeping `D-008`, schema `37 -> 38`, batched `step_runs` query (`TD-299`), `.model_class` + `isAgy` seam, F7 hermetic checks ([details](#r-2026-12-28-03)). |

### R-2026-12-28-01

- **Question (`Q015`):** Review recent bugs (`B120`–`B140` + `CC-060` trial observations), separate true bugs from bad UX and already-fixed items, ground `shark-attack` fixes in `dev-artifacts/shark-attack-v2-plan/implementation-plan.md`, `E38`, `CC-059`, `CC-060`, and `TD-278`/`TD-279` (simplify contracts; do not over-engineer), and scope Bug Sprint `S008`.
- **Missing Product Docs (`deliberate.md` Step 6):** `D01`–`D14` and `docs/personas/` are absent in this brownfield repository (`estate: brownfield`, `initiative_posture: modernize`).
- **Seats:** `product-manager`, `cx-designer`, `architect`, `tech-director` (Chair). `CLIENT: none` (4/4). Deliberation artifact: `dev-artifacts/2026-12-28-council-bug-sprint/brief-and-packet.md`.
- **Ruling & Classification Summary:**
  - **True Bugs (in `S008`):** `B138` (DB-init panic breaks `--json` `COMMAND_ERROR` contract, resized to S/2), `B129` (`create note`/`notes add` fails advertised short task key `E07-F45-001`, XS/1), `B131` (Viewer HTTP 400 + console error on `Idea` keys, XS/1), `B141` (`CC-060` Obs 1: `sprint close` leaks `: repository not found` on missing goal review, XS/1).
  - **Split True Bug + UX Boundary (in `S008` with minimal skill/bundle-first fixes):**
    - `B134` (S/2): Part 1 (`providers/{claude-code,codex}.md` blanket `Sequential` fallback on missing `Interrupt` contradicting `resume.md:151-163`) = True Bug; Part 2 (`providers/antigravity.md` missing) = Deferred `E38-F10` scope / UX gap fixed via unlisted-host fallback rule in `SKILL.md` & `resume.md`.
    - `B135` (S/2): Part 1 (`council.md` assigning sprint ceremonies to nonexistent `scrum-master` persona) = True Bug; Part 2 (no warning on stale pre-`CC-059` `roster.yaml` lacking `cx-designer`) = Bad UX fixed via preflight note in `setup.md` & `deliberate.md`.
    - `B136` + `CC-060` Obs 2 (M/3): Bare `shark plan` epic-only scope = By-Design UX boundary (keep `PortfolioPlanSelectionResponse` unchanged); `align-plan.md`/`deliberate.md` checking bare `shark plan` for sprint/standalone/held rulings + `plan.go:505` calling mutating `resolveNext` on `shark plan bugs|changes|tech-debt` = True Bugs (fix both).
    - `B137` (XS/1): `setup.md` Step 4 unconditional `validate-data` on embedded-only repos + `skills/shark-rider/verbs/run.md` disk citation = True Bugs; `skills/<bundled>/<path>` syntax = By-Design bundle reference (`bundle_references_test.go`) fixed via explicit `shark skill get` lookup note in `shark-attack/SKILL.md` & `deliberate.md`.
  - **Bad UX / Protocol Guidance Gap included in `S008` (owner priority on `shark-attack`, 0 Go edits):** `B140` (S/2): Single-active-sprint and deliverable-only `sprint add` rules stay unchanged in Go; document client-held active-sprint progression options and `sprint add` leaf-entity rule (`no idea keys`) in `council.md` & `client-escalation.md`. *(Amended by `R-2026-12-28-02`: `E19-F08` already allows multiple active sprints.)*
  - **Bad UX (NOT a data bug — excluded from `S008`):** `B139` (`notes search --json` populates `.note.content`, not top-level `.content`); closed (`cancelled`) without breaking JSON wire compatibility and tracked for `--help` / `triage` `jq` doc polish in `CC-061`.
  - **Already Resolved on `main` (closed pre-sprint):** `B125` (`completed`, `9f9cd257`), `B122` (`completed`, `120a90e8` / `8dac2403`), `B123` (`cancelled`, `9f9cd257` / `6dd5f945`). Also `S006` parked `on_hold` (`E43`–`E45` shipped in PRs `#343`, `#346`, `#348`; `origin/E45` tip `428b1e1b` has zero diff against squash commit `2623b32b`).
  - **Deferred outside `S008`:** `B120`, `B121` (older Dec 4 `E42` runner/gatepersist items; sequence with `E07-F46`), Nov bugs (`B098`–`B117`), and full `providers/antigravity.md` (`E38-F10`).
- **Dissent Preserved:** `architect` and `product-manager` favored creating a new `agents/scrum-master.md` persona for `B135`; Chair (`tech-director`) and `cx-designer` ruled to remap sprint ceremonies in `council.md` to existing `product-manager`/`tech-director` (keeping `id: scrum-master` without `persona:` at `members[4]` in `roster-schema.yaml` for index compatibility) to avoid adding a 15th persona unused by any workflow YAML step.
- **Reopens when:** A workflow YAML step dispatches `scrum-master`, installed Antigravity CLI capability evidence is captured (`E38-F10`), view-matched `align-plan.md` still fails consuming-repo operators, or a post-`9f9cd257` gate-loss failure reproduces `B120`/`B121`.

### R-2026-12-28-02

- **Question (`Q016`):** `developer@B140` proved `E19-F08` (`REQ-F-006`) already removed the single-active-sprint constraint (`idx_sprints_active_one` dropped; `TestSprintService_StartSprint_MultipleActiveAllowed`; live `shark sprint start` succeeds while another sprint is active). Only stale help/doc/comment text remains, `shark sprint add` rejecting `idea` keys is confirmed, and `shark idea promote` does not exist (`shark idea convert` is the real command). Decide `B140` scope and whether to lift its `0-Go-edits` limit for stale text.
- **Missing Product Docs (`deliberate.md` Step 6):** `D01`–`D14`, `docs/personas/`, and `docs/product/escalation_triggers.md` are absent in this brownfield repository (`estate: brownfield`, `initiative_posture: modernize`).
- **Seats:** `product-manager`, `cx-designer`, `architect`, `tech-director` (Chair). Unanimous 4/4 Option 1, `WHEN: now`, `CLIENT: none`, zero dissent. Deliberation artifact: `dev-artifacts/2026-12-28-council-b140-ruling/brief-and-packet.md`.
- **Ruling:**
  1. **Truthful `shark-attack` guidance (+ contract tests):** Update `internal/sharkdata/default_data/skills/shark-attack/workflows/council.md` ("Sprint authority") and `context/client-escalation.md` to state that:
     - Multiple sprints **can** be `active` concurrently (`E19-F08`), so when an active sprint holds only client-held work, coordinators may `shark sprint start <next-S###>`, `sprint add` unheld items, close unheld scope via accepted PM `sprint goal-review` + `--carryover=next|backlog`, or run out-of-sprint `/shark-rider run <key>`. Note that each *entity* still has single-active-sprint membership, and keyless `sprint next` spans all active sprints so target `<S###>` explicitly (`shark plan <S###> --json`).
     - `shark sprint add` rejects `idea` keys; convert ideas first via `shark idea convert` (using `task` for direct sprint assignment; verify `epic`/`feature` behavior from code during `research` rather than assuming).
  2. **Lift `B140`'s `0-Go-edits` limit strictly for non-behavioral stale text (zero Go logic change):**
     - Single-active-sprint stale strings: `internal/cli/commands/sprint.go:107` (also says `in_progress` instead of canonical `active`), `internal/services/sprint_crud.go:287,299`, `internal/services/sprint_selection.go:163`, and `docs/cli-reference/sprint-commands.md:329`.
     - Nonexistent `shark idea promote` in active reference files: `.claude/rules/quickref.md:142`, `.claude/rules/cli/commands.md:112`, and `skills/shark-rider/context/entity-crud.md:104`.
  3. **Out of scope / deferred (do not expand `B140`):** No Go behavior change, no `paused` sprint status, no `idea` support in `sprint add`, no edits to historical `docs/plan/E19-*/` archives, no changes to `sprint_assignment.go:76-77,95-98` (`epic`/`feature` error-text discrepancy) or `idea.go:120` `Use:` arg-order wording.
- **Reopens when:** A live Go runtime guard blocks starting a second active sprint, or editing the stale text triggers behavioral or test regressions.

### R-2026-12-28-03

- **Question (`Q017`):** Resolve `E07-F46` Owner Decisions 1–4, the post-draft `CC-056` conflict (all 6 review gates moved from `opus` to `sonnet`/`high`), and Note `9964` / `E07-F47` / `TD-299` guardrails.
- **Missing Product Docs (`deliberate.md` Step 6):** `D01`–`D14`, `docs/personas/`, and `docs/product/escalation_triggers.md` are absent in this brownfield repository (`estate: brownfield`, `initiative_posture: modernize`).
- **Seats:** `product-manager`, `cx-designer`, `architect`, `tech-director` (Chair). Unanimous 4/4 on decisions, `WHEN: now`, `CLIENT: none`. Deliberation artifact: `dev-artifacts/2026-12-28-council-e07-f46-decisions/brief-and-packet.md`.
- **Ruling:**
  1. **D1 (Option 1A — Claude-only defaults):** Shipped classes list Claude only: `deep: ["claude:opus"]`, `balanced: ["claude:sonnet"]`, `fast: ["claude:haiku"]`. Codex and `agy` models are configured per project under `.sharkconfig.json` `routing.classes` / `routing.steps`.
  2. **D2/D3 + `CC-056` (Option 2A — degrade-with-warning):** Preserve `CC-056` (`TestCanonicalVerificationStepsUseClaude`: all 6 review gates remain `balanced` -> `claude:sonnet`/`high`; `feature.code_review` remains `balanced` -> `claude:sonnet`/`xhigh`). Compare models by **model family** (`claude:opus` == `agy:claude-opus-5-5`, distinct from `claude:sonnet`). Keep `independent_of` **declared in canonical review step YAML**. When only 1 route is configured (unconfigured stock default) without an explicit colliding `--route` override, run and record/emit `"independence unverified (single-route config)"`. When `>= 2` routes are configured (even same-family), or when an explicit `--route` / non-stock author family collides, strictly drop matching model families and pause requiring `--route <route> --allow-same-model "<reason>"` (persisted in `step_runs`) if zero routes remain. Unknown author model runs and records `"independence unverified"`.
  3. **D4 (Option 4A — Sonnet default builds):** Keep `balanced` (`claude:sonnet`) in shipped development workflows; configure `agy` per project via `routing.steps` / `routing.classes`.
  4. **Guardrails:**
     - Zero-dependency leaf package `internal/modelclass` (`deep`, `balanced`, `fast`); `internal/sharkdata/validate_refs.go` imports it while keeping `D-008` ("roster `capability_profile` grants no selection, claim, routing, or status authority") intact. *(Minor preference note: `tech-director` suggested `internal/models`; Chair adopted `architect`'s verified zero-dep leaf package `internal/modelclass` matching `internal/entitytype` and `internal/gateresult`.)*
     - Migration is schema **`37 -> 38`** (`internal/db/db.go:43` `CurrentSchemaVersion = 37`), with fresh-vs-upgraded parity.
     - Hierarchy `step_runs` independence checks use **one batched SQL query** with exact `entity_key` matching (no N+1 per child, `TD-299`), indexed on `(entity_type, entity_key, step)`.
     - Inject `.model_class` unconditionally in template `vars` (`""` on direct `launcher:model` pins, mirroring `HarnessIdentity.Vars()`), plus `isAgy` / class helpers in `internal/templates/orchestrator_funcs.go` for `E07-F47`.
     - Extend `internal/runner/claude_envelope.go` to read reported model and output tokens.
     - Update `internal/config/workflow/canonical_provider_test.go` (`assertDispatchActionsSetProvider` checks resolved route; `TestCanonicalVerificationStepsUseClaude` pins the 6 gates to `anthropic`/`sonnet`/`high`).
     - Keep `skills/shark-rider/` edits host-portable for `E07-F48` (`agy` in `E07-F46` is a dispatched worker CLI only).
     - Add all missing and hermetic acceptance checks from `docs/review/consolidation-2026-12-27/plan-docs/deep-review.md` F7.
     - Deliver Phase 1 (Route) and Phase 2 (Trust) sequentially inside `E07-F46` on branch `E07-F46`; no storage beyond `step_runs`, no signatures, no new state machine (`R-2026-12-21-01`).
- **Reopens when:** Benchmarked, account-stable `agy` model rankings exist (reopens 1A/4A), post-`CC-056` defect evidence or client directive overturns `CC-056` (reopens 2A -> 2B, with client cost confirmation), or operators report confusion from single-route `"independence unverified"` notices.
