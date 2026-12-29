---
feature_key: E07-F46
title: Test Plan — Route work by model or model class across Claude, Codex and agy
status: APPROVED
created: 2026-12-28
last_updated: 2026-12-28
feature_spec: docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/spec.md
feature_doc: docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/feature.md
research_report: docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/research-report.md
epic_uat_plan: none (E07 is a placeholder enhancements epic with no uat-plan.md)
standing_direction: docs/product/direction.md
cross_epic_map: docs/product/cross-epic-integration-map.md
---

# Test Plan: E07-F46 — Route work by model or model class across Claude, Codex and agy

**Created:** 2026-12-28  
**Feature Spec:** `docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/spec.md`  
**Feature Doc:** `docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/feature.md`  
**Research Report:** `docs/plan/E07-enhancements/E07-F46-route-work-by-model-or-model-class-across-claude-c/research-report.md`  
**Delivery Structure:** Two sequential PRs inside one feature — **Phase 1 (Route / PR 1)** and **Phase 2 (Trust / PR 2)**  
**Status:** APPROVED (Step 7.5 external red-team CLIs unavailable due to account quota limits; self-audited and documented in §11)

---

## 0. Pre-Work Guard & Standing Direction Report

### Product Critical-Path Guard
- `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
- `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
- `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
- `unresolved prerequisite: docs/plan/product-critical-path.md missing`
- **Gate name:** none can be named (`docs/plan/product-critical-path.md` is absent in this brownfield repository).
- **Relationship to the gate:** cannot be tied to a roadmap gate without `product-critical-path.md`.
- **Executable advancement evidence:** none yet (test planning produces specifications, not production code). Live golden-path advancement evidence for implementation/QA is `AC-05b` (manual `agy` live smoke run via `shark run --once`), `AC-24` (`bench/scripts/canary-runsurface.sh` + X-08 stdout purity), and `make test`.
- **Side-quest call:** proceed — scheduled under council ruling `R-2026-12-28-03` (`WHEN: now`), with missing `D01–D14` recorded as a known brownfield gap in `docs/product/progress.md`.

### Standing Direction (`docs/product/direction.md`)

| Ruling ID | Status | How it governs this test plan |
|---|---|---|
| `R-2026-12-20-01` | In force (client) | Never delete `shark-tasks.db`; verify all production caller paths, signatures, and test patterns directly against source code (`docs/architecture/` excluded except refreshed `tech-stack.md` and test-pinned `coding-standards.md` Quality Limits). |
| `R-2026-12-21-01` | In force (client) | Assert no storage beyond `step_runs`, no filesystem sidecars, no signed receipts, and no attempt-journal state machine. |
| `R-2026-12-28-01` | In force (council) | `B120` (gate replay) and `B121` (squash-merge detection) stay separate work; `TC-12c` explicitly tests the `REQ-F-021` boundary so P2 reruns never overwrite/relaunch persisted un-ingested gate results. |
| `R-2026-12-28-03` | **Provisional** (council; lists reopen triggers) | Governs `1A` Claude-only defaults (`TC-01`), `2A-degrade` preserving `CC-056` (`TC-22`), `internal/modelclass` leaf package keeping `D-008` (`TC-26`), schema `37 -> 38` (`TC-19`), single batched `step_runs` SQL query (`TC-23`), unconditional `.model_class` + `isAgy`/class helpers (`TC-20`), host-portable Rider edits (`TC-25`), and deep-review F7 hermetic checks. If reopened, only the corresponding TCs (`TC-01`, `TC-22`, and class-default fixtures) require revision. |

---

## 1. Spec Drift & Completeness Analysis

### 1.1 Drift Findings (`spec.md` vs. `feature.md`, `R-2026-12-28-03`, and Deep-Review F2/F5/F7)

| # | Area | Finding | Disposition |
|---|---|---|---|
| D-1 | `feature.code_review` default model (`CC-056`) | `feature.md` (drafted 2026-12-22) proposed moving `feature.code_review` to Opus; `spec.md` keeps all 6 review gates on `balanced` (`claude:sonnet`, `high`; `feature.code_review` `xhigh`) with `2A-degrade`. | **Accepted supersession** — explicitly mandated by `R-2026-12-28-03` (Q017, newer than `feature.md`). |
| D-2 | Schema version number | `feature.md:189` cited `36 -> 37`; `spec.md` updates to `37 -> 38`. | **Accepted fix** — resolves deep-review F2 (`CurrentSchemaVersion = 37` on `main`). |
| D-3 | Shared class enum & `D-008` | `feature.md:38` cited reusing the unexported roster constant; `spec.md` creates stdlib-only leaf package `internal/modelclass` and retains `D-008`. | **Accepted fix** — resolves deep-review F5 and `R-2026-12-28-03`. |
| D-4 | `routing` config parse timing (`TD-03`) | `research-report.md` suggested parsing in `Manager.Load()`; `spec.md` `TD-03` parses on demand via `(*Config).Routing()` so `shark admin config` works when `routing` is malformed. | **Accepted intentional deviation** — covered by `AC-21` / `TC-21a`, `TC-21b`. |
| D-5 | Missing CLI handling on read-only commands (`TD-06`) | `spec.md` `TD-06` allows `shark next`, `shark plan`, and `shark admin routes` to return the first candidate plus `missing_cli` notice when zero CLIs are installed, while `shark run` fails pre-claim. | **Accepted intentional deviation** — explicitly documented in `REQ-F-010` and `AC-04`; tested in `TC-04b`. |
| D-6 | `REQ-F-008` unknown `routing.steps` key | `REQ-F-008` specifies that `shark admin routes` reports a `routing.steps` key naming no loaded workflow step as an error (non-zero exit), while dispatch commands (`shark next`/`shark run`) ignore it. `spec.md` §1.6 did not assign a standalone AC row to `REQ-F-008`, folding it implicitly under `AC-04` and `AC-21`. | **Covered explicitly in test plan** — dedicated `TC-04c` traces directly to `REQ-F-008` (paired with `AC-04`/`AC-21`) so this contract cannot be overlooked. |
| D-7 | `step_runs.result` closed lifecycle & `TD-07` tie-breaking | `spec.md` §1.3 defines a 4-state closed lifecycle table with guarded terminal transitions (`WHERE id = ? AND result = 'running'`), insert-failure abort, close-failure stderr warning, and crash-left `running` counting as authored work. `TD-07` specifies `reported_model` picks max-output-token `modelUsage` entry and falls back to `requested_model` on tie/absence. | **Covered explicitly in test plan** — dedicated state-space suite `TC-19c` + `TC-SR-01..04` and `TC-06b` cover every table cell and `TD-07` tie-breaking. |

No unresolved blocking drift or PRD completeness gaps remain. Every design element in `spec.md` §2.2–§2.9 has implementing acceptance criteria and concrete test cases below.

### 1.2 Requirements Traceability Matrix

| Requirement | Phase | Spec AC(s) | Test Case(s) | Coverage Status |
|---|---|---|---|---|
| REQ-F-001 (`internal/modelclass`, roster, D-008) | P1 | AC-26 | `TC-26a`, `TC-26b` | Full |
| REQ-F-002 (shipped Claude-only class lists) | P1 | AC-01 | `TC-01` | Full |
| REQ-F-003 (route syntax `<launcher>:<model>`, bare launcher legacy-only) | P1 | AC-01, AC-03, AC-21 | `TC-01`, `TC-03`, `TC-21a` | Full |
| REQ-F-004 (`class` vs `provider`/`model` exclusion, unknown class, `effort`) | P1 | AC-01, AC-03, AC-15 | `TC-01`, `TC-03`, `TC-15a`, `TC-15b` | Full |
| REQ-F-005 (31 canonical steps -> `class`, 2 `question` steps unchanged) | P1 | AC-01 | `TC-01` | Full |
| REQ-F-006 (`.sharkconfig.json` `routing` block schema & validation) | P1 | AC-02, AC-03, AC-21 | `TC-02`, `TC-03`, `TC-21a` | Full |
| REQ-F-007 (malformed `routing` fails route commands, spares `list`/`admin config`) | P1 | AC-21 | `TC-21b` | Full |
| REQ-F-008 (unknown `routing.steps` key errors in `admin routes`, ignored on dispatch) | P1 | AC-04, AC-21 | `TC-04c` | Full |
| REQ-F-009 (single resolver, precedence, single-step `--route` scope) | P1 | AC-01..04, AC-16 | `TC-01`..`TC-04a`, `TC-16a`, `TC-16b` | Full |
| REQ-F-010 (preflight usability, read-only `missing_cli` notice vs `run` pre-claim fail) | P1 | AC-04, AC-06 | `TC-04b`, `TC-06a` | Full |
| REQ-F-011 (resolve before render, unconditional `model_class`, helpers, goldens) | P1 | AC-20 | `TC-20a`, `TC-20b` | Full |
| REQ-F-012 (`shark admin routes` table + `--json`, read-only/no spawn/no claim) | P1 | AC-04 | `TC-04a`, `TC-04b`, `TC-04c` | Full |
| REQ-F-013 (`AgyDispatcher`, strict envelope decoding, launcher keys) | P1 | AC-05a, AC-05b | `TC-05a`, `TC-05b` | Full |
| REQ-F-014 (pure failure classifiers + zero-token/pre-turn fixture rule) | P1 | AC-06, AC-07, AC-13 | `TC-06a`, `TC-07`, `TC-13` | Full |
| REQ-F-015 (`shark run` fallback table, once-per-route, single dispatch budget) | P1 | AC-06, AC-07, AC-08, AC-13, AC-14 | `TC-06a`, `TC-07`, `TC-08`, `TC-13`, `TC-14` | Full |
| REQ-F-016 (Schema 37->38 `step_runs`, SQLite + `sqld` parity, triggers, health) | P1 | AC-19 | `TC-19a`, `TC-19b`, `TC-19c` | Full |
| REQ-F-017 (`step_runs` lifecycle writes, insert-fail abort, close-fail warn, Claude `reported_model`) | P1 | AC-06, AC-07, AC-08, AC-27 | `TC-06b`, `TC-SR-01`..`TC-SR-04`, `TC-27` | Full |
| REQ-F-018 (`shark claim --route`, `shark release --outcome route_unavailable`, `--harness-model` isolation) | P1 | AC-11 | `TC-11a`, `TC-11b` | Full |
| REQ-F-019 (`NextResponse` additive fields, `provider` vocabulary preserved) | P1 | AC-04, AC-10, AC-22 | `TC-04a`, `TC-10`, `TC-22`, `TC-X11` | Full |
| REQ-F-020 (P2 partway review/QA/approval rerun with clean tree) | P2 | AC-12 | `TC-12a`, `TC-12b` | Full |
| REQ-F-021 (P2 no rerun if gate result already persisted — `B120` boundary) | P2 | AC-12 | `TC-12c` | Full |
| REQ-F-022 (P2 `independent_of` 7 steps + syntax/level/cross-level validation) | P2 | AC-09, AC-15, AC-22 | `TC-09`, `TC-15b`, `TC-22` | Full |
| REQ-F-023 (P2 single batched SQL hierarchy query, exact uppercase key, excludes only `prework_failed`) | P2 | AC-09, AC-23 | `TC-23`, `TC-SR-03` | Full |
| REQ-F-024 (P2 model-family normalization table, effort-suffix strip, `reported_model` precedence) | P2 | AC-09, AC-17, AC-22 | `TC-09`, `TC-17`, `TC-22` | Full |
| REQ-F-025 (P2 independence before availability, §1.4 decision table rows 1–7, `2A-degrade`) | P2 | AC-09, AC-10, AC-17, AC-22 | `TC-09`, `TC-10`, `TC-17`, `TC-22` | Full |
| REQ-F-026 (P2 `--allow-same-model "<reason>"` validation, `--route` requirement, persistence) | P2 | AC-10, AC-18 | `TC-10`, `TC-18` | Full |
| REQ-F-027 (P1 host-portable Rider docs, no Codex fallback, no `$CLAUDE_SID` in edited passages) | P1 | AC-25 | `TC-25` | Full |
| REQ-NF-001 (performance: no extra config read, `<=8` preflights, 1 SQL query) | P1/P2 | AC-21, AC-23 | `TC-21a`, `TC-23` | Full |
| REQ-NF-002 (security: argv-only exec, NUL/syntax validation, credential redaction, envelope strictness) | P1/P2 | AC-05a, AC-18, AC-21 | `TC-05a`, `TC-04b`, `TC-18`, `TC-21a` | Full |
| REQ-NF-003 (compatibility: legacy workflows, additive `NextResponse`, X-07/X-08 unchanged) | P1 | AC-01, AC-03, AC-24 | `TC-01`, `TC-03`, `TC-24a`, `TC-24b` | Full |
| REQ-NF-004 (observability: `run.stage.dispatch` attrs, `run.stage.route_fallback`, stderr only) | P1 | AC-04, AC-06, AC-24 | `TC-04a`, `TC-06a`, `TC-24b` | Full |
| REQ-NF-005 (testability: hermetic saved fixtures, AC-05b manual smoke only) | P1 | AC-05a, AC-05b, AC-06, AC-09 | `TC-05a`, `TC-05b`, `TC-06a`, `TC-09` | Full |
| REQ-NF-006 (migration safety: forward-only single-tx v38 migration) | P1 | AC-19 | `TC-19a`, `TC-19b` | Full |

### 1.3 Acceptance Criteria Quality Review

All 28 acceptance criteria (`AC-01`..`AC-04`, `AC-05a`, `AC-05b`, `AC-06`..`AC-27`) pass the 5 quality checks (unambiguous, testable, traceable, complete, exact expected outputs):
- **Open-ended robustness assertions:** None remain unqualified. Security/input boundaries (`REQ-F-003`, `REQ-F-006`, `REQ-F-026`, `REQ-NF-002`, envelope strictness in `AC-05a`) are closed via explicit attack-class and BVA enumerations in Section 2 and Section 8.
- **Ambiguity clarification noted:** `AC-04` and `AC-21` together cover `REQ-F-008` (unknown `routing.steps` key errors in `shark admin routes` with non-zero exit while dispatch ignores it); `TC-04c` makes this explicit so two developers produce identical assertions.

---

## 2. ISTQB Technique Application (per AC)

Every runtime AC declares at least one ISTQB technique matched to its shape. Per `skills/quality/workflows/state-space-coverage.md`, closed lifecycle field `step_runs.result` (§1.3) uses **State Transition** testing (all values, cross-entity axes, invalid transitions, recovery, and state-addition regression) and §1.4 independence uses **Decision Table** testing (all 7 rows).

| AC | Phase | Technique(s) Applied | Test Cases Generated | Rationale |
|---|---|---|---|---|
| AC-01 | P1 | Equivalence Partitioning + Contract Surface Enumeration | `TC-01` | Enumerates all 33 canonical rows in §2.7 (31 `class`-migrated steps across 3 classes + 2 `question` default steps) against pre-change CLI commands and `CC-056` pinned tuples. |
| AC-02 | P1 | Equivalence Partitioning | `TC-02` | Partitions shipped steps into `balanced` (affected) vs. `deep`/`fast`/`question` (unaffected) under replace-only project `routing.classes.balanced`. |
| AC-03 | P1 | Decision Table | `TC-03` | Combines legacy `provider`/`model` step pin × `routing.steps` override presence/absence × `RouteService.Apply` preservation rule. |
| AC-04 | P1 | Contract Surface Enumeration + Decision Table | `TC-04a`, `TC-04b`, `TC-04c` | Verifies 3-surface parity (`next`, `run --dry-run`, `admin routes`), missing-CLI usability matrix (read-only notice vs. `run` pre-claim fail), and `REQ-F-008` unknown step key handling. |
| AC-05a | P1 | Equivalence Partitioning + Attack-Class Enumeration | `TC-05a` | Tests valid saved `agy` fixtures (legacy narration + strict `gate_result_v1`), rejects prose-wrapped/corrupt/duplicate-key envelopes, and checks argv-only quoting against shell injection. |
| AC-05b | P1 | Contract Surface Enumeration (Manual Live Smoke) | `TC-05b` | End-to-end live `agy` CLI smoke run for both legacy and `gate_result_v1` contracts (explicitly non-CI per `REQ-NF-005`). |
| AC-06 | P1 | State Transition + Equivalence Partitioning | `TC-06a`, `TC-06b`, `TC-SR-01` | Covers all 4 pre-work failure classes with zero output tokens (`missing_cli`, `rejected_model`, `auth_required`, `quota_exhausted`), `running -> prework_failed` + `running -> succeeded`, and Claude `reported_model`/`output_tokens` extraction (`TD-07`). |
| AC-07 | P1 | Boundary Value Analysis + State Transition | `TC-07`, `TC-SR-02` | Tests output-token boundary (`0` pre-work vs. `1` partway vs. `nil`/unknown partway) on mutating `task.development` (`running -> partway_failed`, stop run). |
| AC-08 | P1 | Equivalence Partitioning + State Transition | `TC-08` | Partitions admitted verdicts (`pass`, `fail`, `blocked`, `on_hold`) across legacy and `gate_result_v1`; all transition `running -> succeeded` with zero fallback attempts. |
| AC-09 | P2 | Decision Table + Equivalence Partitioning | `TC-09` | Exercises model-family normalization (`claude-opus`, effort suffix stripping, `reported_model` precedence) and §1.4 row 3 (strict drop colliding -> `verified`), plus independence-before-availability ordering. |
| AC-10 | P2 | Decision Table + State Transition | `TC-10` | Exercises §1.4 row 4 (strict all-collide -> pause `no_independent_route`, 0 `step_runs` rows) and row 5 (`--route` + `--allow-same-model` -> `overridden`). |
| AC-11 | P1 | Equivalence Partitioning + State Transition | `TC-11a`, `TC-11b` | Tests host `shark claim --route` (resolved/fallback vs. explicit override; `--harness-model` isolation) and `shark release --session` transitions (`running -> succeeded` vs. `--outcome route_unavailable` -> `running -> prework_failed`). |
| AC-12 | P2 | Decision Table + State Transition | `TC-12a`, `TC-12b`, `TC-12c` | Combines step rerunnability (`independent_of`, `phase: qa`, non-review) × working-tree state (clean / dirty inside run dir / dirty tracked or untracked outside run dir) × persisted gate result (`REQ-F-021` `B120` guard) × remaining candidates. |
| AC-13 | P1 | Equivalence Partitioning + Attack-Class Enumeration | `TC-13` | Tests unrecognized errors across all 3 launchers (exit codes, truncated/malformed JSON, unknown quota phrasing) — must classify `unrecognized` -> `partway_failed` and stop. |
| AC-14 | P1 | Boundary Value Analysis | `TC-14` | Tests candidate-list exhaustion at `1`, `3`, and `8` (max) routes: each called at most once, all attempts count as 1 against `--once`/dispatch budget, error names all attempts. |
| AC-15 | P1/P2 | Equivalence Partitioning + Decision Table | `TC-15a`, `TC-15b` | Tests workflow validation combinations of `class`, `provider`, `model`, `effort`, unknown class names, and P2 `independent_of` syntax/level/missing-target validation. |
| AC-16 | P1 | Decision Table + State Transition | `TC-16a`, `TC-16b` | Tests all 3 precedence levels (`flag` > `config_step` > `workflow_step`) and verifies `--route` applies only to the first worker stage (not stage 2 or cascade children). |
| AC-17 | P2 | Decision Table | `TC-17` | Exercises §1.4 row 2: zero prior rows, `prework_failed`-only rows, empty `requested_model`/`reported_model` rows, and mixed known+unknown authors (strict still drops known colliding family). |
| AC-18 | P2 | Boundary Value Analysis + Attack-Class Enumeration | `TC-18` | Tests `--allow-same-model` reason byte length (`0`, `1`, `500`, `501`), invalid UTF-8, embedded NUL, missing `--route` usage error across `next`/`run`/`claim`, and byte-exact persistence. |
| AC-19 | P1 | Contract Surface Enumeration + State Transition | `TC-19a`, `TC-19b`, `TC-19c`, `TC-SR-03`, `TC-SR-04` | Verifies Schema 37->38 fresh vs. upgraded parity on SQLite and `sqld`, rollback atomicity, health shapes, v37 exhaustiveness guards, cascade triggers, and `step_runs.result` closed-lifecycle invalid transitions, recovery, and state-addition regression. |
| AC-20 | P1 | Contract Surface Enumeration + Equivalence Partitioning | `TC-20a`, `TC-20b` | Verifies unconditional `model_class` injection (`deep`, `balanced`, `fast`, `""`), `isDeep`/`isBalanced`/`isFast`/`isAgy` helpers, render-order inversion, and byte-identical shipped golden prompts. |
| AC-21 | P1 | Boundary Value Analysis + Equivalence Partitioning + Attack-Class Enumeration | `TC-21a`, `TC-21b` | Tests `routing` config BVA (class list len `0`, `1`, `8`, `9`; model len `0`, `1`, `128`, `129`), duplicates, unknown keys, wrong types, whitespace/NUL/`:`, bare launcher rejection, and on-demand parse isolation (`list`/`admin config` still work). |
| AC-22 | P2 | Decision Table | `TC-22` | Exercises §1.4 rows 1, 6, 7 and strictness boundary: stock single-route Sonnet review -> `unverified_single_route` + exact notice; 2-route same-family or project single-route or `--route` -> strict pause; non-colliding single shipped route -> `verified`; step without `independent_of` -> `not_required`. |
| AC-23 | P2 | Boundary Value Analysis + Contract Surface Enumeration | `TC-23` | Proves single batched SQL query (`query_count == 1`) for an epic with 3 features × 20 tasks, exact uppercase `entity_key` matching (index usage via `EXPLAIN QUERY PLAN`), and exclusion of `prework_failed` only. |
| AC-24 | P1 | Contract Surface Enumeration | `TC-24a`, `TC-24b` | Executes unmodified X-07 canary (`bench/scripts/canary-runsurface.sh`) and X-08 stdout purity suite (`e40_i03_liveness_contract_test.go#TC-002` + `run_stdout_purity_test.go`). |
| AC-25 | P1 | Content-Only Direct-File Contract Check | `TC-25` | Verifies `skills/shark-rider/verbs/run.md` and `context/host-adapter-contract.md` directly on disk + manual policy review (`content-only`, no prose simulation). |
| AC-26 | P1 | Equivalence Partitioning + Contract Surface Enumeration | `TC-26a`, `TC-26b` | Verifies `internal/modelclass` values/order/validity, stdlib-only import guard, `validateSharkAttackRoster` adoption, and `D-008` comment preservation. |
| AC-27 | P1 | Equivalence Partitioning | `TC-27` | Verifies bug `gate_result_v1` Claude step keeps `--output-format text`, records `requested_model`, leaves `reported_model == ""` and `output_tokens == NULL`. |

---

## 3. ISO 25010 Coverage Matrix

Every cell is deliberate. `✅` cites covering test case(s) or build/lint gates (`make check-file-length && make fmt && make vet && make lint`). Every `N/A` is justified in the notes below.

| AC | Functional | Performance | Compat | Usability | Reliability | Security | Maintainability | Portability |
|---|---|---|---|---|---|---|---|---|
| AC-01 | ✅ TC-01 | N/A (1) | ✅ TC-01 | N/A (2) | N/A (3) | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-02 | ✅ TC-02 | N/A (1) | ✅ TC-02 | N/A (2) | N/A (3) | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-03 | ✅ TC-03 | N/A (1) | ✅ TC-03 | N/A (2) | N/A (3) | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-04 | ✅ TC-04a..c | N/A (1) | ✅ TC-04a | ✅ TC-04a..c | ✅ TC-04b | ✅ TC-04b | ✅ lint/500L | N/A (5) |
| AC-05a | ✅ TC-05a | N/A (1) | ✅ TC-05a | N/A (2) | ✅ TC-05a | ✅ TC-05a | ✅ lint/500L | N/A (5) |
| AC-05b | ✅ TC-05b | N/A (1) | N/A (6) | N/A (2) | ✅ TC-05b | N/A (4) | N/A (7) | N/A (5) |
| AC-06 | ✅ TC-06a..b | N/A (1) | N/A (6) | ✅ TC-06a | ✅ TC-06a, SR-01 | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-07 | ✅ TC-07 | N/A (1) | N/A (6) | ✅ TC-07 | ✅ TC-07, SR-02 | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-08 | ✅ TC-08 | N/A (1) | N/A (6) | N/A (2) | ✅ TC-08 | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-09 | ✅ TC-09 | N/A (1) | N/A (6) | ✅ TC-09 | ✅ TC-09 | ✅ TC-09 | ✅ lint/500L | N/A (5) |
| AC-10 | ✅ TC-10 | N/A (1) | ✅ TC-10 | ✅ TC-10 | ✅ TC-10 | ✅ TC-10 | ✅ lint/500L | N/A (5) |
| AC-11 | ✅ TC-11a..b | N/A (1) | ✅ TC-11a | N/A (2) | ✅ TC-11b | ✅ TC-11a | ✅ lint/500L | N/A (5) |
| AC-12 | ✅ TC-12a..c | N/A (1) | ✅ TC-12c | N/A (2) | ✅ TC-12a..c | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-13 | ✅ TC-13 | N/A (1) | N/A (6) | ✅ TC-13 | ✅ TC-13 | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-14 | ✅ TC-14 | ✅ TC-14 | N/A (6) | ✅ TC-14 | ✅ TC-14 | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-15 | ✅ TC-15a..b | N/A (1) | ✅ TC-15a | ✅ TC-15a..b | N/A (3) | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-16 | ✅ TC-16a..b | N/A (1) | N/A (6) | N/A (2) | ✅ TC-16b | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-17 | ✅ TC-17 | N/A (1) | ✅ TC-17 | ✅ TC-17 | ✅ TC-17 | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-18 | ✅ TC-18 | N/A (1) | N/A (6) | ✅ TC-18 | N/A (3) | ✅ TC-18 | ✅ lint/500L | N/A (5) |
| AC-19 | ✅ TC-19a..c | N/A (1) | ✅ TC-19a..b | N/A (2) | ✅ TC-19a..c, SR-03..04 | N/A (4) | ✅ lint/500L | ✅ TC-19b |
| AC-20 | ✅ TC-20a..b | N/A (1) | ✅ TC-20a..b | N/A (2) | N/A (3) | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-21 | ✅ TC-21a..b | ✅ TC-21a | ✅ TC-21b | ✅ TC-21b | ✅ TC-21b | ✅ TC-21a | ✅ lint/500L | N/A (5) |
| AC-22 | ✅ TC-22 | N/A (1) | ✅ TC-22 | ✅ TC-22 | ✅ TC-22 | ✅ TC-22 | ✅ lint/500L | N/A (5) |
| AC-23 | ✅ TC-23 | ✅ TC-23 | N/A (6) | N/A (2) | ✅ TC-23 | ✅ TC-23 | ✅ lint/500L | ✅ TC-23 |
| AC-24 | ✅ TC-24a..b | N/A (1) | ✅ TC-24a..b | N/A (2) | N/A (3) | N/A (4) | ✅ lint/500L | N/A (5) |
| AC-25 | ✅ TC-25 | N/A (1) | ✅ TC-25 | ✅ TC-25 | N/A (3) | N/A (4) | N/A (8) | ✅ TC-25 |
| AC-26 | ✅ TC-26a..b | N/A (1) | ✅ TC-26b | N/A (2) | N/A (3) | N/A (4) | ✅ TC-26a, lint | N/A (5) |
| AC-27 | ✅ TC-27 | N/A (1) | ✅ TC-27 | N/A (2) | ✅ TC-27 | N/A (4) | ✅ lint/500L | N/A (5) |

**N/A Justifications:**
1. **Performance:** Pure in-memory resolution/validation/CLI formatting with O(1) bounded work (`<=8` candidates); performance-sensitive paths are explicitly covered by `TC-14` (bounded attempt ceiling), `TC-21a` (no extra disk read; `<=8` candidate cap), and `TC-23` (single batched SQL query + index usage).
2. **Usability:** Internal or non-diagnostic pass-through path where error/notice copy is covered by the adjacent diagnostic ACs (`TC-04`, `TC-06a`, `TC-07`, `TC-09`, `TC-10`, `TC-13`, `TC-14`, `TC-15`, `TC-17`, `TC-18`, `TC-21b`, `TC-22`, `TC-25`).
3. **Reliability:** Pure deterministic mapping, schema validation, or doc check with no failure-recovery/retry/stateful lifecycle.
4. **Security:** No untrusted input parsing, shell/process boundary, persistence query, secret surface, or independence trust enforcement in that specific AC.
5. **Portability:** OS/backend-neutral Go logic; backend portability (SQLite vs. Turso/`sqld`) is covered in `TC-19b` and `TC-23`, and host-CLI portability (no Claude-only `$CLAUDE_SID`) is covered in `TC-25`.
6. **Compatibility:** New feature behavior with no legacy consumer contract beyond those tested in `TC-01`, `TC-03`, `TC-04a`, `TC-20a`, `TC-24a..b`, `TC-27`.
7. **Maintainability (AC-05b):** Manual operational smoke procedure, not Go source code.
8. **Maintainability (AC-25):** Markdown skill/doc content only; verified by `shark_rider_contract_test.go` and human review.

### Coverage Gaps
- **Live `agy` CLI availability in CI (`AC-05b`):** Automated CI has no live `agy` credentials/account, so live `agy` execution is intentionally deferred from CI to a documented manual smoke run (`TC-05b`) per `REQ-NF-005` and deep-review F7; deterministic decoder/argv/failure-classifier behavior is fully CI-covered by `TC-05a`, `TC-06a`, and `TC-13`.
- **Host-adapter conformance for `agy` as a host (`providers/antigravity.md`):** Explicitly out of scope (`spec.md` §1.7); owned by `E38-F10`.

---

## 4. Observability Design (per behavior — Step 5.7)

> **Implementation hook:** The `Log`, `Stderr / Wire`, and `Test assertion` columns below are binding implementation requirements for E07-F46 tasks (`internal/runner/logging.go`, `internal/cli/commands/run.go`, `internal/cli/commands/next*.go`, `internal/services/route_service.go`). QA verifies every entry in automated tests.

| Behavior | Metric | Log (`slog` / stderr) | Trace span | Alert threshold | Test assertion |
|---|---|---|---|---|---|
| Stage dispatch route selection (`REQ-NF-004`) | `step_runs` row count (SQLite/Turso; no separate OTEL counter required by spec) | `INFO run.stage.dispatch` gains attrs `route`, `model_class`, `route_source`, `attempt` (when `obs.Enabled`); stderr progress line prints chosen route (`shark run` / `--dry-run`) | Existing `shark.run` / stage context propagation (no new span required) | N/A (CLI tool) | `TC-04a` (stderr `--dry-run` route line), `TC-06a` (captures `slog` handler & asserts `run.stage.dispatch` attrs), `TC-24b` (0 bytes leaked to stdout) |
| Pre-work fallback or P2 review rerun (`REQ-NF-004`, `REQ-F-015`, `REQ-F-020`) | `step_runs` rows (`prework_failed` / `partway_failed` per attempt) | `WARN run.stage.route_fallback` with attrs `entity_key`, `status`, `run_id`, `route`, `next_route`, `failure_class`, `attempt` (and `output_tokens` when known); stderr progress prints fallback notice | Existing stage context | N/A | `TC-06a` & `TC-12a` (assert `run.stage.route_fallback` slog record + attrs; assert stdout untouched) |
| `step_runs` close failure (`REQ-F-017`) | N/A | `WARN` diagnostic written to stderr naming entity/step/error; stage outcome unchanged | N/A | N/A | `TC-SR-04` (injects finish error, asserts stderr warning present and `RunResult.Outcome` unchanged) |
| Guarded terminal `step_runs` no-op (`§1.3`) | N/A | `DEBUG` log when `WHERE id = ? AND result = 'running'` affects 0 rows | N/A | N/A | `TC-SR-03` (double-finish logs debug no-op and preserves terminal row) |
| Read-only missing CLI or unverified independence notice (`REQ-F-010`, `REQ-F-025`) | N/A | `NextResponse.RouteNotice` (`missing_cli`, `"independence unverified (single-route config)"`, `"independence unverified"`) and `shark admin routes` `missing_cli[]` field | Existing `shark.next` span | N/A | `TC-04b`, `TC-17`, `TC-22` |
| Strict independence block (`REQ-F-025`) | N/A | `NextResponse.RouteBlock{Reason: "no_independent_route", Detail: "..."}` (`action: pause`); `shark run` `RunResult{Outcome: "paused", Error: "..."}` naming author families & dropped routes | Existing `shark.run` / `shark.next` span | N/A | `TC-10`, `TC-22` |
| Credential redaction on route errors (`REQ-NF-002`) | N/A | Error text passed through `routeDiagnosticText` before stderr/JSON emission | N/A | N/A | `TC-04b` (injects `Authorization: Bearer secret` in preflight error, asserts redacted output) |
| Pure value/normalization helpers (`internal/modelclass`, `routing.ParseRoute`, `routing.NormalizeFamily`, `Classify*`) | `internal — no observability` | `internal — no observability` (pure stdlib functions; callers emit the structured events above) | N/A | N/A | Unit assertions in `TC-06a`, `TC-09`, `TC-13`, `TC-21a`, `TC-26a` |

---

## 5. Cross-Feature Contract Tests (`I-##`)

Parent epic `E07` (`docs/plan/E07-enhancements/epic.md`) is a placeholder enhancements epic and has **no `E07-interaction-map.md`**. Per `spec.md` §2.8, E07-F46 produces and consumes **zero `I-##` rows**, and no synthetic `I-##` IDs are invented here.

The two named sibling-feature seams recorded in `spec.md` §2.8 are explicitly verified by this test plan:

| Sibling Feature | Direction | Seam Description | Shape Source | Verification Pointer (this plan) |
|---|---|---|---|---|
| `E07-F47` (`draft` — Prompt audit & model-class guidance) | Producer (`E07-F46` → `E07-F47`) | Unconditional `vars["model_class"]` (`""` on direct pins / non-dispatch) + `isDeep`, `isBalanced`, `isFast`, `isAgy` template helpers in `internal/templates/orchestrator_funcs.go` | `spec.md` §1.2 `REQ-F-011`, §2.8; `R-2026-12-28-03` | `TC-20a`, `TC-20b` (`internal/cli/commands/next_golden_test.go`, `internal/templates/orchestrator_funcs_test.go`, `internal/cli/commands/next_run_harness_parity_test.go`) |
| `E07-F48` / `E38-F13` (`draft` — Shark Rider distribution) | Constraint (`E07-F46` preserves portability) | Edited passages in `skills/shark-rider/verbs/run.md` and `skills/shark-rider/context/host-adapter-contract.md` are host-neutral (no `$CLAUDE_SID`, no Codex fallback, `agy` as dispatched CLI only) | `spec.md` §1.2 `REQ-F-027`, §2.8; `R-2026-12-28-03` | `TC-25` (`internal/config/shark_rider_contract_test.go`, `internal/cli/commands/b075_lease_documentation_test.go` — `content-only`) |

---

## 6. Cross-Epic Integration Tests (`X-##`)

Per `docs/product/cross-epic-integration-map.md` (verified live on 2026-12-28) and `spec.md` §2.9, E07-F46 neither owns nor creates any `X-##` row (`E07` has no `E07-cross-epic-map.md`). Because E07-F46 modifies code on three existing `X-##` surfaces, it declares **Validates** obligations for `X-07`, `X-08`, and `X-11`. None of these rows are deferred in `docs/product/progress.md`.

| X-## | Role | Global Map Status | Producer / Consumer | Contract / Shape Source (matches `cross-epic-integration-map.md`) | Product Map Test Coverage Pointer | E07-F46 Test Case(s) |
|---|---|---|---|---|---|---|
| **X-07** | Validates (non-regression) | `assigned` | Producer: E22 (`E22-F08`) → Consumer: E40 (`E40-F02`) | E40 architecture "Run lifecycle and isolation contract" and "Metric collection and artifact schema"; E22-F08 `RunController` surface | `bench/scripts/canary-runsurface.sh` (E40 UAT-01, UAT-07, and the X-07 canary) | `TC-24a` (runs `bench/scripts/canary-runsurface.sh` unchanged; asserts `RunResult` and `StageLog` JSON field sets, transcript bytes, and `--workdir` agent cwd are unmodified per `TD-11`) |
| **X-08** | Validates (non-regression) | `assigned` | Producer: E40 (`E40-F04`) → Consumer: E22 / all `shark run --json` stdout callers | E40 architecture "Run liveness contract"; `internal/cli/commands/run.go` progress callback and ticker | `tests/contracts/e40_i03_liveness_contract_test.go#TC-002` (source guard) & `internal/cli/commands/run_stdout_purity_test.go` (runtime half) (E40 UAT-06) | `TC-24b` (runs both tests unchanged plus verifies new route/fallback stderr progress & `slog` events write 0 bytes to stdout) |
| **X-11** | Validates (non-regression) | `assigned` | Producer: E38 (`E38-F07`, `E38-F09`) → Consumer: E40 (`E40-F08`) | E38-F07 and E38-F09 feature contracts; Shark Rider run procedure; E40 architecture "Lifecycle v2 controller boundary" | E40 UAT-11 and UAT-12 (owned by E40); producer-surface proof in `internal/cli/commands/next_golden_test.go`, `internal/cli/commands/next_run_harness_parity_test.go`, `internal/config/shark_rider_contract_test.go` | `TC-04a`, `TC-11a`, `TC-20a`, `TC-25` (proves `NextResponse` additions are strictly `omitempty`, stock prompt bytes & `prompt_sha256` are unchanged, `shark claim` without `--route` is unchanged, and Rider contract tests pass) |

---

## 7. Caller-Path Contracts Summary (Step 5.8)

> **Implementation hook:** Developer red-phase tests MUST drive the production entrypoint with the production argument shape listed below. Mocking above the listed seam without a justified opt-out is a code-review/QA blocker.

| TC | Production Entrypoint | Lowest Allowed Mock Seam | Forbidden Mocks | Counter-Factual |
|---|---|---|---|---|
| `TC-01` | `workflow.LoadMultiLevelWorkflowFromYAMLDir(canonicalWorkflowDir, "")` + `RouteService.Resolve(ctx, RouteRequest{...})` + `ClaudeDispatcher.BuildCommand(input)` | `Usable` closure returning `nil` (no subprocesses); real embedded YAML files | Do not mock `routing.Resolve` or `workflow.LoadMultiLevelWorkflowFromYAMLDir`; do not assert raw `Step.Provider` instead of resolved route | If a shipped YAML step drops `effort: high` or maps `opus` to `balanced`, the resolved tuple and `BuildCommand` diverge from §2.7 and fail `TC-01`. |
| `TC-02` | `RouteService.Resolve(ctx, RouteRequest{...})` backed by `config.Manager.Load()` on temp `.sharkconfig.json` | `Usable` closure returning `nil` | Do not construct `*routing.Config` manually bypassing `(*config.Config).Routing()`; do not merge shipped list into project list | If `routing.classes.balanced` merges with `claude:sonnet` instead of replacing it, `candidates` length is 2 instead of 1 and fails `TC-02`. |
| `TC-03` | `RouteService.Resolve` + `RouteService.Apply(populatedAction, decision)` via `populateNextAction` / `next_action.go` | `Usable` closure + mock `ActionService` returning legacy `OrchestratorAction{Provider:"anthropic", Model:"opus"}` | Do not mock `RouteService.Apply` or `routing.Resolve` | If legacy `provider`/`model` takes precedence over `routing.steps`, or if `Apply` mutates a `workflow_step` legacy action unnecessarily, `TC-03` fails. |
| `TC-04a` | `runNext` (`--json`), `runInvocation.prepare` (`--dry-run` stderr), and `runAdminRoutes` (`--json`) against identical fixture config & PATH | Mock `EntityTransitioner` / `PlaceholderGenerator` / `ActionService` (for `next`/`run`); injected `lookPathFunc` on dispatchers | Do not mock `RouteService` or `routing.Resolve` in any of the 3 callers | If `shark admin routes` computes routes with its own helper diverging from `next` or `run`, the 3 outputs disagree on `route`/`class`/`route_source` and fail `TC-04a`. |
| `TC-04b` | `runNext` (`--json`), `runAdminRoutes` (`--json`), and `acquireRunLeaseForRunnableAction` → `preflightActionRouteBeforeClaim` | Injected `lookPathFunc` returning `exec.ErrNotFound` (or preflight error containing `Authorization: Bearer ...`) | Do not bypass `preflightActionRouteBeforeClaim`; do not mock `RouteService` | If `shark next` blocks on missing CLI, or if `shark run` claims the entity before failing, or leaks a Bearer token in diagnostics, `TC-04b` fails. |
| `TC-04c` | `runAdminRoutes` (`--json` & exit code) and `runNext` against temp `.sharkconfig.json` with `routing.steps["task.nonexistent"] = "fast"` | Real `workflow.LoadMultiLevelWorkflowFromYAMLDir` + real `(*config.Config).Routing()`; mock transitioner for `next` | Do not mock `RouteService` or workflow loader | If `shark admin routes` silently ignores an unknown step key (exit 0) or `shark next` aborts on it, `TC-04c` fails. |
| `TC-05a` | `AgyDispatcher.Dispatch(ctx, input)` + `runner.IngestGateResult` / `runner.recommendedOutcome` | `AgyDispatcher.cmdFactory` spawning a test helper subprocess printing saved fixtures from `internal/runner/testdata/launchers/agy/` | Do not bypass `AgyDispatcher.Dispatch` by calling `decodeAgyEnvelope` alone; do not mock `IngestGateResult` | If `AgyDispatcher` strips prose incorrectly or accepts prose around a `gate_result_v1` JSON object, `TC-05a` catches the transport or ingestion bug. |
| `TC-05b` | Live CLI `shark run --once <key> --route agy:<model>` (manual smoke) | None (live production binary + real `agy` CLI in isolated scratch project) | All mocks forbidden | If live `agy` CLI flags or JSON schema differ from saved fixtures, live workflow advancement fails. |
| `TC-06a` | `RunController.Run(ctx, key, opts)` with real `RouteService` + real `ClassifyClaude`/`ClassifyCodex`/`ClassifyAgy` | Mock `EntityTransitioner`, `PlaceholderGenerator`, `ActionService`, in-memory `StepRunRepository`, and fake `AgentDispatcher` returning saved pre-work error fixtures | Do not mock `RouteService.Resolve`, `Classify*`, or `controller_route.go` loop | If `RunController` fails to classify Claude quota with 0 tokens as pre-work, or skips `step_runs` recording or `run.stage.route_fallback` slog event, `TC-06a` fails. |
| `TC-06b` | `ClaudeDispatcher.Dispatch(ctx, input)` (via `cmdFactory` fixture) → `RunController.Run` → `StepRunRepository.Finish` | `ClaudeDispatcher.cmdFactory` printing saved real Claude JSON envelopes; in-memory `StepRunRepository` | Do not mock `decodeClaudeEnvelope` or `captureClaude` | If `reported_model` picks an alphabetical `modelUsage` key instead of max `output_tokens` (or fails to fall back to `requested_model` on tie), `TC-06b` fails. |
| `TC-07` | `RunController.Run(ctx, key, opts)` on `task.development` | Mock `EntityTransitioner`, `PlaceholderGenerator`, `ActionService`, in-memory `StepRunRepository`, fake `AgentDispatcher` | Do not mock `Classify*` or fallback loop | If a failure with `output_tokens = 1` or `output_tokens = nil` triggers fallback to candidate 2 on `task.development`, candidate 2 dispatch count > 0 fails `TC-07`. |
| `TC-08` | `RunController.Run(ctx, key, opts)` with admitted `fail` / `blocked` verdicts (legacy & `gate_result_v1`) | Mock `EntityTransitioner`, `PlaceholderGenerator`, `ActionService`, in-memory `StepRunRepository`, fake `AgentDispatcher` | Do not mock `admitDispatchResult` or `IngestGateResult` | If `RunController` treats an admitted `fail` verdict as a dispatch failure and tries fallback route 2, dispatch count == 2 fails `TC-08`. |
| `TC-09` | `RouteService.Resolve` + `RunController.Run` for `feature.approval` with `independent_of: [task.development]` | In-memory `StepRunRepository` (for unit/service) + real SQLite `StepRunRepository` (in integration `IS-4`); `Usable` closure | Do not mock `routing.Resolve` or `routing.NormalizeFamily` | If `agy:claude-opus-9-9` is not normalized to `claude-opus`, or if availability filter runs before independence filter, `TC-09` fails. |
| `TC-10` | `acquireRunLeaseForRunnableAction` / `RunController.Run` (`shark run`) and `runNext` (`shark next`) with and without `--route` + `--allow-same-model` | Mock `EntityTransitioner`, `ActionService`, in-memory `StepRunRepository`, fake `AgentDispatcher` | Do not mock `RouteService.Resolve` or `preflightActionRouteBeforeClaim` | If `shark run` claims the entity before pausing on `no_independent_route`, writes a `step_runs` row on pause, or omits `override_reason`, `TC-10` fails. |
| `TC-11a` | `runClaim` (`shark claim KEY --route ... --harness claude --harness-model opus`) → `ClaimService.Claim` + `RouteService.StartHostRun` | Mock `ClaimRepository`, in-memory `StepRunRepository`, mock `ActionService` | Do not mock `RouteService.StartHostRun` or `ClaimService.Claim` | If `--harness-model opus` leaks into `step_runs.requested_model` instead of `sonnet`, or `recorded_by != "claim"`, `TC-11a` fails. |
| `TC-11b` | `ClaimService.Release(ctx, entityType, entityKey, sessionID, outcome, force)` with real `RouteService.FinishSession` hook | Mock `ClaimRepository`, in-memory `StepRunRepository` | Do not call `StepRunRepository.FinishBySession` directly bypassing `ClaimService.Release` hook | If `shark release --outcome route_unavailable` closes the row as `succeeded` instead of `prework_failed`, `TC-11b` fails. |
| `TC-12a` | `RunController.Run(ctx, key, opts)` on rerunnable step (`feature.code_review` with `independent_of` and `feature.qa` with `phase: qa`) | Temp git repo (clean tree / artifact inside `.shark/runs/`); mock `EntityTransitioner`, `ActionService`, in-memory `StepRunRepository`, fake `AgentDispatcher` | Do not mock `filterReviewStatus` / `untrackedOutsideRunner` dirty-tree check | If a clean-tree partway failure on a review/QA step stops instead of rerunning candidate 2, or reopens row 1 instead of inserting row 2, `TC-12a` fails. |
| `TC-12b` | `RunController.Run(ctx, key, opts)` on rerunnable step when fake dispatcher modifies/creates a file outside `.shark/runs/` before failing | Real temp git repo (`git init` + initial commit); mock transitioner/action/repo/dispatcher | Do not mock git status dirty check | If a dirty tracked/untracked file outside run dir still triggers candidate 2 rerun, `TC-12b` fails. |
| `TC-12c` | `RunController.Run(ctx, key, opts)` on `gate_result_v1` review step with pre-existing persisted un-ingested gate result (`gatepersist`) | Temp run dir with persisted gate file; mock transitioner/action/repo/dispatcher | Do not mock gatepersist presence check | If P2 rerun relaunches candidate 2 despite an existing persisted gate result (`REQ-F-021` / `B120`), `TC-12c` fails. |
| `TC-13` | `RunController.Run(ctx, key, opts)` with real `ClassifyClaude`/`ClassifyCodex`/`ClassifyAgy` | Fake `AgentDispatcher` returning unrecognized error/stderr/truncated JSON; in-memory `StepRunRepository` | Do not mock `Classify*` | If an unrecognized error is optimistically classified as pre-work and triggers fallback, candidate 2 runs and fails `TC-13`. |
| `TC-14` | `RunController.Run(ctx, key, RunOptions{MaxDispatches: 1})` with 3 (and 8) candidates all pre-work failing | Fake `AgentDispatcher` per launcher returning pre-work quota error; in-memory `StepRunRepository` | Do not mock `controller_route.go` loop or `dispatchBudget` | If any route is attempted twice, or if 3 attempts consume 3 dispatch-budget slots, or error omits an attempted route, `TC-14` fails. |
| `TC-15a` | `workflow.ValidateWorkflowForLevel(wf, level)` and `workflow.LoadMultiLevelWorkflowFromYAMLDir` and `workflow_validate_actions.go` | None (pure config/YAML validation over temp YAML dir) | Do not bypass `ValidateWorkflowForLevel` with struct-only unit helpers | If a step with both `class` and `model` passes validation, or error omits step name, or `workflow validate` warns on valid `class`-only step, `TC-15a` fails. |
| `TC-15b` | `workflow.LoadMultiLevelWorkflowFromYAMLDir` (P2 cross-level `independent_of` check) | Temp workflow YAML dir | Do not skip multi-level loader | If `independent_of: [task.does_not_exist]` passes load or invalid level syntax passes, `TC-15b` fails. |
| `TC-16a` | `RouteService.Resolve` via `runNext` (`--route`) / config / workflow | Temp `.sharkconfig.json` + workflow; mock transitioner | Do not mock `routing.Resolve` | If `config_step` overrides `--route`, or `workflow_step` overrides `config_step`, `TC-16a` fails. |
| `TC-16b` | `RunController.Run(ctx, key, RunOptions{RouteOverride: "agy:fixture-neon"})` across 2 stages and a cascade child | Mock transitioner advancing stage 1 -> stage 2 and cascade child; fake dispatchers | Do not mock `controller_run.go` stage loop or `runChild` options forwarding | If `--route` leaks into stage 2 or into a cascade child run, stage 2 uses `agy:fixture-neon` and fails `TC-16b`. |
| `TC-17` | `RouteService.Resolve` + `RunController.Run` (P2 unknown/empty authors) | In-memory `StepRunRepository` returning 0 rows, `prework_failed`-only rows, or empty-model rows | Do not mock `routing.Resolve` | If unknown author blocks the review instead of running with `unverified_unknown_model`, or fails to drop a known colliding family when mixed with an unknown author, `TC-17` fails. |
| `TC-18` | `runNext`, `runRun`, `runClaim` flag parsing + `RouteService.Resolve` + `StepRunRepository.Insert` | Mock transitioner/claim repo; real `StepRunRepository` (SQLite) for persistence half | Do not mock CLI flag validation or `routing.Resolve` | If `--allow-same-model` without `--route` succeeds, or >500B/NUL/invalid-UTF8 reason passes, or stored reason is trimmed/truncated, `TC-18` fails. |
| `TC-19a` | `db.InitImmediateDB`, `db.ApplySchemaAndMigrations`, `db.ApplySchemaIfNeeded`, `db.CheckHealth`, `TestSchemaV37_ExhaustivenessGuards` | None — real temp SQLite DB (per Testing Golden Rule for `internal/db`) | Never mock SQLite for schema/migration tests | If upgraded v37->v38 differs from fresh v38 in columns, indexes, or cascade triggers, or misses `health_table_shapes.go`, `TC-19a` fails. |
| `TC-19b` | `db.ApplySchemaAndMigrations` / `db.InitDB` over `sqld` (`internal/db/dual_backend_sqld_test.go`) | None — real ephemeral `sqld` process (existing dual-backend harness) | Never mock libsql driver | If v38 DDL or partial index syntax fails on Turso/`sqld`, `TC-19b` fails. |
| `TC-19c` | Real SQLite `StepRunRepository` + parent entity delete (`DELETE FROM tasks/features/epics/bugs/change_cards/tech_debts/sprints/questions`) | None — real temp SQLite DB (per Testing Golden Rule for `internal/repository`) | Never mock SQL triggers | If `step_runs` lacks a cascade delete trigger for any entity type, orphaned rows remain and fail `TC-19c`. |
| `TC-SR-01..04` | `steprun.Repository` (`Insert`, `Finish`, `FinishBySession`, `ListAuthorsForHierarchy`) + `RunController.Run` | Real temp SQLite DB for `steprun.Repository` tests; mock `StepRunRepository` for `RunController` insert/close error injection | Do not bypass `WHERE id = ? AND result = 'running'` guard | If terminal row can be overwritten, or invalid `result` string bypasses `CHECK`, or insert failure still spawns subprocess, or new state enum is added without updating DDL/author query, `TC-SR-01..04` fail. |
| `TC-20a` | `TestRenderedPromptsGolden` (`templates.NewOrchestratorRenderer`) + `populateNextAction` + `RunController.stageVars`/`stageAction` | Mock transitioner/placeholders for `next`/`run`; real embedded prompts & `orchestratorFuncs` | Do not mock `templates.OrchestratorRenderer` or `RouteService` | If `model_class` is absent on direct route or non-dispatch action, or shipped prompt bytes change, `TC-20a` fails. |
| `TC-20b` | `templates.NewOrchestratorRenderer.Render` executing `{{if isDeep .model_class}}`, `isBalanced`, `isFast`, `isAgy` | Real template engine with custom test template | Do not call Go helper functions directly bypassing `text/template` | If `isDeep ""` errors in Go `text/template` or `isAgy` fails to match `"agy"`, `TC-20b` fails. |
| `TC-21a` | `(*config.Config).Routing()` + `routing.ParseRoute` + `routing.ValidateConfig` | Temp `.sharkconfig.json` loaded via `config.NewManager(path).Load()` | Do not bypass JSON unmarshaling into `Config.RawData` | If a 9-element class list, duplicate route, 129-char model, bare launcher in config, or extra `routing` member silently passes, `TC-21a` fails. |
| `TC-21b` | `runNext`, `runRun`, `runClaim --route`, `runAdminRoutes` (must fail with path) AND `shark list` / `shark admin config` (must succeed) | Temp `.sharkconfig.json` with malformed `routing`; mocked repositories for CLI commands | Do not parse `routing` inside `Manager.Load()` | If `Manager.Load()` fails on malformed `routing`, `shark list` and `shark admin config` break and fail `TC-21b`; if route commands ignore it, they also fail `TC-21b`. |
| `TC-22` | `RouteService.Resolve` + `runNext` + `RunController.Run` across §1.4 rows 1, 6, 7 & strictness matrix | In-memory `StepRunRepository` with Sonnet author rows; `Usable` closure | Do not mock `routing.Resolve` or `routing.FilterIndependence` | If stock single-route review pauses (violating `2A-degrade`/`CC-056`), or 2-route same-family degrades instead of pausing, `TC-22` fails. |
| `TC-23` | `steprun.Repository.ListAuthorsForHierarchy(ctx, entityType, entityKey, steps)` wrapped in `dsnOpenConnector` query counter | Real temp SQLite DB with `dsnOpenConnector` / `interceptConn` (reused from `internal/db/v37_cutover_test.go`) | Do not mock SQL execution | If implementation loops per child feature/task (N+1 queries) or uses `UPPER(entity_key)` (full table scan in `EXPLAIN QUERY PLAN`), `TC-23` fails. |
| `TC-24a` | `bench/scripts/canary-runsurface.sh` (X-07) | Unmodified canary harness against compiled `shark` binary | Do not edit canary to accept new `RunResult`/`StageLog` fields | If any field is added to/changed in `RunResult` or `StageLog`, X-07 canary fails `TC-24a`. |
| `TC-24b` | `tests/contracts/e40_i03_liveness_contract_test.go#TestTC002_X08StdoutPurity` + `internal/cli/commands/run_stdout_purity_test.go#TestTC002_X08StdoutPurityRuntimeHalf` (X-08) | Existing test seams (unchanged) | Do not weaken AST guard or stdout decoder | If route/fallback logging writes to `os.Stdout`, X-08 fails `TC-24b`. |
| `TC-25` | `internal/config/shark_rider_contract_test.go` + `internal/cli/commands/b075_lease_documentation_test.go` (direct-file check) | `content-only` justification: markdown Rider procedures (`verbs/run.md`, `context/host-adapter-contract.md`); verifies required directives, absence of legacy Codex fallback & `$CLAUDE_SID` in edited passages, and local reference existence; no simulated prose state machines | Do not simulate policy prose as runtime code | If old "Codex fallback" text or `$CLAUDE_SID` remains in edited Rider passages, or `--route`/`fallback_routes`/`route_unavailable` is missing, `TC-25` fails. |
| `TC-26a` | `internal — function under test is the production entrypoint`: `modelclass.IsValid`, `modelclass.All()` (stdlib-only leaf package with no logic above it) + `go/parser` import guard | None (pure leaf package) | N/A (leaf package) | If `internal/modelclass` imports any non-stdlib package or omits/reorders `deep`/`balanced`/`fast`, `TC-26a` fails. |
| `TC-26b` | `sharkdata.Validate` / `validateSharkAttackRoster` (`internal/sharkdata/validate_refs.go`) | Temp `shark-data` directory with valid & invalid `capability_profile` roster entries | Do not mock `modelclass.IsValid` | If `validate_refs.go` retains a divergent private map or drops the `D-008` non-authority comment, `TC-26b` fails. |
| `TC-27` | `ClaudeDispatcher.Dispatch` + `RunController.Run` on bug `gate_result_v1` step | `ClaudeDispatcher.cmdFactory` returning raw `gate_result_v1` text output; in-memory `StepRunRepository` | Do not mock `claudeOutputFormat` or `buildClaudeArgs` | If bug `gate_result_v1` switches away from `--output-format text`, or populates fake `reported_model`/`output_tokens`, `TC-27` fails. |

---

## 8. Acceptance Test Cases (AC Test Matrix)

Each test case maps 1:1 to `spec.md` §1.6 ACs and §1.2 requirements. Phase tags (`P1` = PR 1 Route, `P2` = PR 2 Trust) mark the delivery checkpoint.

### TC-01: Golden Stock Routes & Canonical Workflow Baseline (AC-01, P1)

**Feature Requirement:** `REQ-F-002`, `REQ-F-004`, `REQ-F-005`, `REQ-F-009`, `REQ-NF-003`  
**Acceptance Criterion:** `AC-01` (Feature Check 1 — hermetic golden baseline)  
**Technique Applied:** Equivalence Partitioning + Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Maintainability  
**Caller-Path Contract:** See §7 `TC-01`.  
**Preconditions:** Canonical workflows loaded from `internal/sharkdata/default_data/workflow/`; `.sharkconfig.json` has no `routing` block; `Usable` returns `nil` for all routes.  
**Input:** Every one of the 33 dispatch steps listed in `spec.md` §2.7 (`bug.*`, `change.*`, `epic.*`, `feature.*`, `sprint.*`, `task.development`, `tech-debt.*`, `question.open`, `question.answering`).  
**Expected Output:**
- Every row resolves with `route_source = "workflow_step"`, `list_origin = "shipped"`, exact `class`, `route`, and `effort` matching §2.7 (including all 6 `CC-056` review gates -> `balanced` / `claude:sonnet` / `high`, and `feature.code_review` -> `balanced` / `claude:sonnet` / `xhigh`).
- `NextResponse.Provider` for every Claude row is `"anthropic"` (`TD-04`).
- `ClaudeDispatcher.BuildCommand(input)` for every step matches the exact pre-change CLI command string built from legacy `provider: anthropic` + `model` + `effort`.
- `question.open` and `question.answering` resolve to bare `claude` (default model, `model_class = ""`, no `--model` flag).
- Updated `TestCanonicalWorkflows_SpawnAndResumeActionsSetProvider`, `TestCanonicalVerificationStepsUseClaude`, and `reworkBaselineTuples` pass.

**Edge Cases:**
- `tech-debt.in_progress` (`action: check_or_resume`): resolves identically to `spawn_agent` (`balanced`, `claude:sonnet`, empty effort).
- Empty `effort` on `bug.development` vs. `effort: low` on `epic.assessment` vs. `effort: xhigh` on `feature.code_review`: `--effort` omitted when empty, passed verbatim otherwise.

**Negative Cases:**
- No shipped YAML step sets both `class` and `provider`/`model`; no shipped class list contains any `codex:` or `agy:` route (`R-2026-12-28-03` 1A).

---

### TC-02: Project Class List Replace-Only Override (AC-02, P1)

**Feature Requirement:** `REQ-F-006`, `REQ-F-009`  
**Acceptance Criterion:** `AC-02` (Feature Check 2)  
**Technique Applied:** Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility  
**Caller-Path Contract:** See §7 `TC-02`.  
**Preconditions:** Stock canonical workflows; `.sharkconfig.json` contains `{"routing": {"classes": {"balanced": ["codex:fixture-terra"]}}}`.  
**Input:** Resolve all 33 steps from §2.7.  
**Expected Output:**
- Every `balanced` step (23 steps in §2.7) resolves to `route = "codex:fixture-terra"`, `provider = "openai"`, `launcher = "codex"`, `model = "fixture-terra"`, `model_class = "balanced"`, `list_origin = "project"`, `candidates = ["codex:fixture-terra"]` (length 1 — NOT merged with `claude:sonnet`), `fallback_routes = []`.
- Every `deep` step (3 steps: `epic.refinement`, `epic.design`, `feature.specification`) still resolves to `claude:opus` (`list_origin = "shipped"`).
- Every `fast` step (5 steps: `bug.research`, `change.research`, `epic.assessment`, `feature.assessment`, `tech-debt.research`) still resolves to `claude:haiku` (`list_origin = "shipped"`).
- `question.open` and `question.answering` (2 steps) remain bare `claude`.

**Edge Cases:**
- Multi-route project class `balanced: ["codex:fixture-terra", "agy:fixture-neon"]`: `chosen = codex:fixture-terra`, `fallback_routes = ["agy:fixture-neon"]`, still no `claude:sonnet` appended.

**Negative Cases:**
- Workflow YAML files on disk are unmodified; `claude:sonnet` MUST NOT appear anywhere in `candidates` or `fallback_routes` for `balanced`.

---

### TC-03: Legacy Workflow Pin Overridden by `routing.steps` (AC-03, P1)

**Feature Requirement:** `REQ-F-003`, `REQ-F-004`, `REQ-F-006`, `REQ-F-009`, `REQ-NF-003`  
**Acceptance Criterion:** `AC-03` (Feature Check 3)  
**Technique Applied:** Decision Table  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility  
**Caller-Path Contract:** See §7 `TC-03`.  
**Preconditions:** Legacy workflow copy with `feature.specification` pinning `provider: anthropic, model: opus, effort: high` (no `class` field).  
**Input:**
- Case A: `.sharkconfig.json` sets `routing.steps["feature.specification"] = "agy:fixture-neon"`.
- Case B: `.sharkconfig.json` sets `routing.steps["feature.specification"] = "deep"` with `routing.classes.deep = ["codex:fixture-sol"]`.
- Case C: `.sharkconfig.json` has no `routing.steps` entry for `feature.specification`.

**Expected Output:**
- Case A: `route = "agy:fixture-neon"`, `launcher = "agy"`, `provider = "agy"`, `model = "fixture-neon"`, `model_class = ""`, `route_source = "config_step"`, `effort = "high"` preserved.
- Case B: `route = "codex:fixture-sol"`, `launcher = "codex"`, `provider = "openai"`, `model_class = "deep"`, `route_source = "config_step"`.
- Case C: `route = "claude:opus"`, `launcher = "claude"`, `provider = "anthropic"`, `model_class = ""`, `route_source = "workflow_step"`, `RouteService.Apply` leaves legacy `PopulatedAction` untouched.

**Edge Cases:**
- Legacy step using `provider: openai, model: gpt-5.3-codex` maps to launcher `codex` and preserves `provider = "openai"`.
- Step key normalization: `tech-debt.in_progress` and `tech_debt.in_progress` normalize via `entitytype.NormalizeWorkflowLevel`.

**Negative Cases:**
- Legacy step without `routing.steps` override MUST NOT be rejected for lacking `class`.

---

### TC-04a: Three-Surface Parity (`shark next`, `shark run --dry-run`, `shark admin routes`) (AC-04, P1)

**Feature Requirement:** `REQ-F-009`, `REQ-F-012`, `REQ-F-019`, `REQ-NF-004`  
**Acceptance Criterion:** `AC-04` (Feature Check 4)  
**Technique Applied:** Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability  
**Caller-Path Contract:** See §7 `TC-04a`.  
**Preconditions:** Entity `E07-F46` at status `specification`; `.sharkconfig.json` with `routing.classes.deep = ["codex:fixture-sol", "claude:opus"]`; both `codex` and `claude` pass `lookPath`.  
**Input:** Run (1) `shark next E07-F46 --json`, (2) `shark run E07-F46 --dry-run`, (3) `shark admin routes --json` (and human table output).  
**Expected Output:**
- All three report `route = "codex:fixture-sol"`, `model_class = "deep"`, `route_source = "workflow_step"`.
- `shark next --json` includes `launcher: "codex"`, `provider: "openai"`, `model: "fixture-sol"`, `model_class: "deep"`, `route: "codex:fixture-sol"`, `route_source: "workflow_step"`, `fallback_routes: ["claude:opus"]`.
- `shark run --dry-run` prints the route line (`codex:fixture-sol`, `deep`, `workflow_step`) to stderr; stdout JSON (when `--json` set) remains pure `RunResult`.
- `shark admin routes --json` returns array entries with `{step, class, route, route_source, candidates, missing_cli, independent_of, error}` (P1 `independent_of` empty), spawns 0 subprocesses, opens 0 claims, and makes 0 DB writes.

**Observability Evidence:** Stderr progress line in `--dry-run` names `codex:fixture-sol`; `shark admin routes` writes zero DB mutations.  
**Edge Cases:** Human-readable table output of `shark admin routes` displays every dispatch step across all 7 loaded workflows.  
**Negative Cases:** `shark admin routes` MUST NOT invoke `ClaimService.Claim` or `AgentDispatcher.Dispatch`.

---

### TC-04b: Missing CLI Usability Matrix & Diagnostic Redaction (AC-04, `REQ-F-010`, `REQ-NF-002`, P1)

**Feature Requirement:** `REQ-F-010`, `REQ-F-012`, `REQ-NF-002` (`TD-06`)  
**Acceptance Criterion:** `AC-04`  
**Technique Applied:** Decision Table + Attack-Class Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability, Reliability, Security  
**Caller-Path Contract:** See §7 `TC-04b`.  
**Preconditions:** `routing.classes.deep = ["codex:fixture-sol", "agy:fixture-neon"]`.  
**Input:**
- Case 1 (partial availability): `codex` missing from `lookPath`, `agy` present.
- Case 2 (zero availability): both `codex` and `agy` missing from `lookPath`.
- Case 3 (credential leak probe): preflight returns error containing `Authorization: Bearer sk-secret-123` and `api_key=topsecret`.

**Expected Output:**
- Case 1: `shark next`, `shark run` pre-claim preflight, and `shark admin routes` all skip `codex:fixture-sol` (recorded in skipped/`missing_cli`) and pick `agy:fixture-neon`; `shark run` proceeds to claim.
- Case 2: `shark next --json`, `shark plan` (via `resolveNext`), and `shark admin routes --json` DO NOT error or pause — they return first candidate `codex:fixture-sol` with `route_notice` / `missing_cli` citing both missing CLIs. `shark run` fails **before calling `ClaimService.Claim`** with an error naming both `codex:fixture-sol` (`codex`) and `agy:fixture-neon` (`agy`).
- Case 3: Emitted error text passes through `routeDiagnosticText`; neither `sk-secret-123` nor `topsecret` appears in stderr or error output.

**Negative Cases:** `shark run` MUST NOT acquire a claim when zero candidates are usable; read-only `shark next` MUST NOT fail on a headless CI host with no CLIs installed.

---

### TC-04c: Unknown `routing.steps` Key Handling (`REQ-F-008`, P1)

**Feature Requirement:** `REQ-F-008`  
**Acceptance Criterion:** `AC-04`, `AC-21`  
**Technique Applied:** Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability  
**Caller-Path Contract:** See §7 `TC-04c`.  
**Preconditions:** `.sharkconfig.json` contains `routing.steps: {"task.nonexistent_step": "fast", "task.development": "balanced"}`.  
**Input:** Run (1) `shark admin routes --json` and (2) `shark next <task-key> --json` (task in `development`).  
**Expected Output:**
- `shark admin routes` reports an entry with non-empty `error` naming `task.nonexistent_step` and exits non-zero.
- `shark next` (and `shark run`) ignores `task.nonexistent_step` and resolves `task.development` normally.

**Negative Cases:** `shark admin routes` MUST NOT exit 0 when a `routing.steps` key matches no loaded workflow step.

---

### TC-05a: Hermetic `AgyDispatcher` Fixtures & Strict Envelope Decoding (AC-05a, P1)

**Feature Requirement:** `REQ-F-013`, `REQ-NF-002`, `REQ-NF-005` (`TD-13`)  
**Acceptance Criterion:** `AC-05a` (Feature Check 5 — hermetic)  
**Technique Applied:** Equivalence Partitioning + Attack-Class Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability, Security  
**Caller-Path Contract:** See §7 `TC-05a`.  
**Preconditions:** Saved, redacted real `agy` CLI fixtures committed under `internal/runner/testdata/launchers/agy/`:
- `success_legacy_narration.json` (narration before `RECOMMENDED OUTCOME: pass`)
- `success_gate_result_v1.json` (result field is exact `worker-control` JSON envelope)
- `invalid_gate_with_prose.json` (result field has prose before/after the JSON envelope)
- `quota_exit3.json` (exit code 3 JSON quota error)
- `unknown_model_exit1.txt` / `unsupported_effort_exit1.txt` (exit code 1)

**Input:** Drive `AgyDispatcher.BuildCommand` and `AgyDispatcher.Dispatch` across all fixtures, plus feed decoded `WorkerReply` into `runner.recommendedOutcome` (legacy) and `runner.IngestGateResult` (`gate_result_v1`).  
**Expected Output:**
- `BuildCommand` emits `agy -p <instruction> --output-format json --model <m> --effort <e>` (omitting `--model`/`--effort` when empty; NO `--dangerously-skip-permissions` or `--print-timeout` per `TD-13`).
- `defaultDispatchers()` registers keys `"agy"`, `"claude"`, `"codex"` alongside `""`, `"anthropic"`, `"openai"`.
- Legacy fixture: `WorkerReply` decoded cleanly; `recommendedOutcome` returns `pass`.
- `gate_result_v1` fixture: `WorkerReply` equals exact trimmed JSON envelope; `IngestGateResult` succeeds.
- Prose-wrapped `gate_result_v1` fixture: `IngestGateResult` REJECTS it (no fallback, `invalid_output` / `partway_failed`).

**Edge Cases:**
- Duplicate JSON keys, trailing garbage after `}`, non-UTF-8 bytes, or empty `result` in agy JSON output -> rejected as `InvalidProviderEnvelopeError` (`invalid_output`).
- Model string with shell metacharacters (e.g., `fixture-model;rm`, `$(id)`) rejected by route validation before reaching `BuildCommand`; valid punctuation (`.`/`-`/`_`) passed as single argv element without shell interpolation.

**Negative Cases:**
- Prose containing a fake `{"kind":"final",...}` snippet MUST NEVER be accepted by `IngestGateResult`.
- `AgyDispatcher.BuildCommand` MUST NOT emit `DefaultDisallowedTools` flags unsupported by `agy`.

---

### TC-05b: Manual Live `agy` Smoke Run (AC-05b, P1 — Manual, Non-CI)

**Feature Requirement:** `REQ-F-013`, `REQ-NF-005`  
**Acceptance Criterion:** `AC-05b` (Feature Check 5 — live)  
**Technique Applied:** Contract Surface Enumeration (Manual Live E2E)  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** Live production binary `shark run --once <key> --route agy:<account-model>`; zero mocks.  
**Preconditions:**
1. Installed `agy` CLI signed into an account with available quota.
2. Ephemeral scratch project created via `scripts/shark-scratch-env.sh` (removed immediately after verification per `CLAUDE.md` Clean Up After Yourself).
3. Two test entities in the scratch project: one at a legacy-contract step (e.g. feature `assessment`) and one at a `gate_result_v1` step (e.g. feature `specification` or `test_planning`).

**Input:**
```bash
shark run --once <legacy-key> --route agy:<valid-account-model>
shark run --once <gate-key> --route agy:<valid-account-model>
```

**Expected Output:**
- Both commands exit 0 with `Outcome: "completed"` and advance their respective entities to the next workflow status.
- `sqlite3 <scratch-db> "SELECT entity_key, step, launcher, requested_model, result FROM step_runs;"` shows two `succeeded` rows with `launcher = 'agy'`.
- Scratch project directory is deleted after evidence is captured.

**Negative Cases:** Run MUST NOT be executed against the repo's real `shark-tasks.db` (`R-2026-12-20-01`).

---

### TC-06a: Pre-Work Fallback Across Launchers & Observability (AC-06, P1)

**Feature Requirement:** `REQ-F-014`, `REQ-F-015`, `REQ-F-017`, `REQ-NF-004`  
**Acceptance Criterion:** `AC-06` (Feature Check 6)  
**Technique Applied:** State Transition + Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability, Reliability  
**Caller-Path Contract:** See §7 `TC-06a`.  
**Preconditions:** `routing.classes.balanced = ["claude:fixture-sonnet", "codex:fixture-terra"]`; fake Claude dispatcher returns saved Claude usage-limit fixture (`usage.output_tokens = 0`); fake Codex dispatcher returns admitted `pass` reply; custom `slog.Handler` captures structured logs.  
**Input:** `RunController.Run(ctx, "T-E07-F46-001", RunOptions{MaxDispatches: 1})`. Also table-driven subtests covering all 4 pre-work failure classes across Claude/Codex/agy fixtures:
1. `missing_cli` (`*ToolNotFoundError`)
2. `rejected_model` (agy exit 1 unknown model; agy exit 1 Carbon + `xhigh` unsupported effort)
3. `auth_required` (saved auth-required fixture, 0 tokens)
4. `quota_exhausted` (Claude usage-limit JSON, Codex startup quota stderr, agy exit 3 JSON quota)

**Expected Output:**
- `RunResult.Outcome == "completed"`, entity transitions forward.
- `step_runs` contains exactly 2 rows for the step:
  - Row 1: `attempt = 1`, `launcher = "claude"`, `requested_model = "fixture-sonnet"`, `model_class = "balanced"`, `route_source = "workflow_step"`, `recorded_by = "run"`, `result = "prework_failed"`, `failure_class = "quota_exhausted"`, `output_tokens = 0`, `ended_at IS NOT NULL`.
  - Row 2: `attempt = 2`, `launcher = "codex"`, `requested_model = "fixture-terra"`, `result = "succeeded"`, `failure_class = ""`, `ended_at IS NOT NULL`.
- Prompt rendered **once** before the loop and reused verbatim for attempt 2.

**Observability Evidence:**
- `slog` contains two `run.stage.dispatch` events with `route`, `model_class = "balanced"`, `route_source = "workflow_step"`, `attempt = 1` and `attempt = 2`.
- `slog` contains one `run.stage.route_fallback` event with `route = "claude:fixture-sonnet"`, `next_route = "codex:fixture-terra"`, `failure_class = "quota_exhausted"`, `attempt = 1`.
- Stderr progress callback receives fallback notification; stdout remains untouched.

**Edge Cases:** Fallback succeeds on candidate 3 after candidate 1 (`missing_cli`) and candidate 2 (`rejected_model`).  
**Negative Cases:** If `quota_exhausted` JSON reports `usage.output_tokens = 12` (> 0), it MUST NOT be classified as pre-work and MUST NOT fall back (verified alongside `TC-07`).

---

### TC-06b: Claude `reported_model` & `output_tokens` Envelope Extraction (`TD-07`, P1)

**Feature Requirement:** `REQ-F-017` (`TD-07`)  
**Acceptance Criterion:** `AC-06`, `AC-17`  
**Technique Applied:** Equivalence Partitioning + Boundary Value Analysis  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** See §7 `TC-06b`.  
**Preconditions:** Saved Claude JSON success envelopes under `internal/runner/testdata/launchers/claude/`:
1. Multi-model `modelUsage`: `{"claude-haiku-4-5": {"outputTokens": 40}, "claude-sonnet-4-6": {"outputTokens": 1250}}`, `usage.output_tokens: 1290`.
2. Tied `modelUsage`: two models both have `outputTokens: 500`.
3. Absent `modelUsage`: only `usage.output_tokens: 300`.
4. Error envelope (`is_error: true`, `subtype: "error_during_execution"`) with usage-limit text and `usage.output_tokens: 0`.

**Input:** `ClaudeDispatcher.Dispatch(ctx, input)` with `input.Model = "sonnet"` across all 4 fixtures, wired into `RunController` -> `StepRunRepository`.  
**Expected Output:**
- Case 1: `DispatchResult.ReportedModel = "claude-sonnet-4-6"`, `*OutputTokens = 1290`; persisted in `step_runs.reported_model` and `step_runs.output_tokens`.
- Case 2 (tie): falls back to `requested_model` (`"sonnet"`).
- Case 3 (absent `modelUsage`): falls back to `requested_model` (`"sonnet"`), `output_tokens = 300`.
- Case 4 (error envelope): success decoder still rejects it strictly; lenient read-only classifier extracts `quota_exhausted` and `*OutputTokens = 0`.

**Negative Cases:** Lenient error-envelope reading MUST NEVER allow an `is_error: true` envelope to pass `decodeClaudeEnvelope` as a success.

---

### TC-07: Mutating Step Partway Failure Stops Without Fallback (AC-07, P1)

**Feature Requirement:** `REQ-F-014`, `REQ-F-015`, `REQ-F-017`  
**Acceptance Criterion:** `AC-07` (Feature Check 7)  
**Technique Applied:** Boundary Value Analysis + State Transition  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability, Reliability  
**Caller-Path Contract:** See §7 `TC-07`.  
**Preconditions:** `task.development` with `balanced = ["claude:fixture-sonnet", "codex:fixture-terra"]`.  
**Input:** Two BVA cases on attempt 1 failure:
- Case A (token boundary `output_tokens = 1`): Claude returns quota error with `usage.output_tokens = 1`.
- Case B (unknown token count `output_tokens = nil`): Codex exits 1 mid-turn with non-pre-work stderr and no token count.

**Expected Output:**
- Both cases: `RunResult.Outcome == "failed"`, entity status unchanged, lease released, Codex/second dispatcher call count == **0**.
- `step_runs` contains exactly **1** row with `result = "partway_failed"` (`output_tokens = 1` in Case A; `output_tokens IS NULL` in Case B).

**Edge Cases:** `output_tokens = 0` on an `unrecognized` error class is STILL `partway_failed` (both recognized pre-work class AND zero tokens are required).  
**Negative Cases:** Second dispatcher MUST NOT be invoked; entity MUST NOT advance.

---

### TC-08: Admitted `fail` or `blocked` Verdict Never Triggers Fallback (AC-08, P1)

**Feature Requirement:** `REQ-F-015`, `REQ-F-017`  
**Acceptance Criterion:** `AC-08` (Feature Check 8)  
**Technique Applied:** Equivalence Partitioning + State Transition  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** See §7 `TC-08`.  
**Preconditions:** `routing.classes.balanced = ["claude:fixture-sonnet", "codex:fixture-terra"]`.  
**Input:**
- Case A: Legacy step returns `RECOMMENDED OUTCOME: fail`.
- Case B: `gate_result_v1` step returns valid JSON envelope with `"recommended_outcome": "fail"`.
- Case C: `gate_result_v1` step returns valid JSON envelope with `"recommended_outcome": "blocked"` and `no_kickback_reason`.

**Expected Output:**
- Exactly **1** dispatch occurs in each case (Codex call count == 0).
- `step_runs` contains 1 row with `result = "succeeded"`, `failure_class = ""`.
- Workflow routes according to the admitted outcome (`fail` / `blocked`).

**Negative Cases:** Fallback loop MUST NOT treat a `fail` or `blocked` gate verdict as a launcher failure.

---

### TC-09: Model-Family Independence Filtering & Ordering (AC-09, P2)

**Feature Requirement:** `REQ-F-022`, `REQ-F-023`, `REQ-F-024`, `REQ-F-025`  
**Acceptance Criterion:** `AC-09` (Feature Check 9 — hermetic fixture names)  
**Technique Applied:** Decision Table (§1.4 Row 3) + Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability, Reliability, Security  
**Caller-Path Contract:** See §7 `TC-09`.  
**Preconditions:** `feature.approval` declares `independent_of: [task.development]`. Child task `E07-F46-001` has a `step_runs` row for `task.development` with `launcher = "claude"`, `requested_model = "fixture-opus"`, `reported_model = "claude-opus-4-5-20250929"`, `result = "succeeded"`. Project config sets `routing.classes.balanced = ["claude:opus", "agy:claude-opus-9-9", "codex:fixture-sol"]`.  
**Input:** Resolve and run `feature.approval` for `E07-F46`.  
**Expected Output:**
- `NormalizeFamily` maps `claude-opus-4-5-20250929`, `opus`, and `claude-opus-9-9` all to `"claude-opus"`, maps all 4 Claude tiers (`opus`, `sonnet`, `haiku`, `fable`, e.g. `fable` / `claude-fable-1` -> `"claude-fable"`), and maps `fixture-sol` (plus `fixture-sol-xhigh` -> `fixture-sol`) to `"fixture-sol"`.
- `claude:opus` and `agy:claude-opus-9-9` are dropped with skip reason `"same_family"`.
- `codex:fixture-sol` is chosen; `independence = "verified"` recorded in `Decision` and `step_runs`.

**Edge Cases:**
- **Independence-before-availability ordering (`REQ-F-025`):** `candidates = ["claude:opus", "codex:fixture-sol"]` where `claude` is installed and `codex` is missing from PATH. Under strict enforcement, `claude:opus` is dropped first; remaining candidate `codex:fixture-sol` fails availability, so `shark run` fails with missing CLI rather than falling back to `claude:opus`!
- **`reported_model` precedence:** Author row has `requested_model = "sonnet"` but `reported_model = "claude-opus-4-6"` -> author family is `"claude-opus"`, NOT `"claude-sonnet"`.
- **Effort-suffix stripping:** `gemini-4-neon-high`, `gemini-4-neon-xhigh`, `gemini-4-neon-none`, `gemini-4-neon-low`, `gemini-4-neon-medium`, `gemini-4-neon-max` all normalize to `"gemini-4-neon"`.
- **Rework & `running` rows count:** Author row with `result = "partway_failed"` or `result = "running"` still blocks matching reviewer family.

**Negative Cases:**
- `prework_failed` author row MUST NOT block `claude:opus`.
- `claude:sonnet` author MUST NOT block `claude:opus` (different tier family).

---

### TC-10: Strict Independence Pause & `--allow-same-model` Override (AC-10, P2)

**Feature Requirement:** `REQ-F-019`, `REQ-F-025`, `REQ-F-026`  
**Acceptance Criterion:** `AC-10` (Feature Check 10)  
**Technique Applied:** Decision Table (§1.4 Rows 4 & 5) + State Transition  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability, Reliability, Security  
**Caller-Path Contract:** See §7 `TC-10`.  
**Preconditions:** Child `task.development` authored by `claude-opus`; `feature.approval` configured with multi-route `["claude:opus", "agy:claude-opus-5-5"]` (strict enforcement).  
**Input:**
- Step 1: `shark next E07-F46 --json` and `shark run E07-F46` (no override).
- Step 2: `shark run E07-F46 --route claude:opus --allow-same-model "owner ok"`.

**Expected Output:**
- Step 1 (`shark next`): `action = "pause"`, `route_block = {reason: "no_independent_route", detail: "<names claude-opus and dropped routes>"}`.
- Step 1 (`shark run`): fails pre-claim with `RunResult.Outcome = "paused"`, `Error` naming `claude-opus` and both dropped routes; `ClaimService.Claim` call count == 0; `step_runs` row count == 0.
- Step 2: dispatches `claude:opus`, inserts `step_runs` row with `independence = "overridden"`, `override_reason = "owner ok"`, `route_source = "flag"`.

**Negative Cases:**
- `--allow-same-model` MUST NOT apply when passed with a non-colliding or unspecified route (missing `--route` tested in `TC-18`).
- Step 1 MUST NOT insert any `step_runs` row or acquire a lease.

---

### TC-11a: Host Claim `--route` Provenance & `--harness-model` Isolation (AC-11, P1)

**Feature Requirement:** `REQ-F-018`  
**Acceptance Criterion:** `AC-11` (Feature Check 11)  
**Technique Applied:** Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Security  
**Caller-Path Contract:** See §7 `TC-11a`.  
**Preconditions:** Task `T-E07-F46-001` in `development` (stock resolved route `claude:sonnet`, class `balanced`, fallback `["codex:fixture-terra"]`).  
**Input:**
- Case A (matches resolved route): `shark claim T-E07-F46-001 --route claude:sonnet --harness claude --harness-model opus`.
- Case B (matches fallback route): `shark claim T-E07-F46-001 --route codex:fixture-terra --harness claude --harness-model opus`.
- Case C (explicit override not in candidates): `shark claim T-E07-F46-001 --route agy:fixture-neon --harness claude --harness-model opus`.
- Case D (no `--route`): `shark claim T-E07-F46-001 --harness claude --harness-model opus`.

**Expected Output:**
- Case A: `step_runs` row inserted with `recorded_by = "claim"`, `step = "development"`, `session_id = claim.SessionID`, `launcher = "claude"`, `requested_model = "sonnet"`, `model_class = "balanced"`, `route_source = "workflow_step"`, `result = "running"`.
- Case B: `requested_model = "fixture-terra"`, `model_class = "balanced"`, `route_source = "workflow_step"` (inherits resolver's class/source).
- Case C: `launcher = "agy"`, `requested_model = "fixture-neon"`, `model_class = ""`, `route_source = "flag"`.
- Case D: claim succeeds; **0** `step_runs` rows inserted (backward-compatible).

**Negative Cases:** `opus` (from `--harness-model`) MUST NEVER appear in `step_runs.requested_model` or `step_runs.reported_model`.

---

### TC-11b: Host Release Session Closure (`route_unavailable` vs. Normal) (AC-11, `REQ-F-018`, P1)

**Feature Requirement:** `REQ-F-018`, §1.3  
**Acceptance Criterion:** `AC-11`  
**Technique Applied:** State Transition  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** See §7 `TC-11b`.  
**Preconditions:** Open claim session `sess-1` with a `claim`-recorded `running` `step_runs` row; another session `sess-2` with its own `running` row; a third `run`-recorded `running` row sharing no session.  
**Input:**
- Case A: `ClaimService.Release(ctx, "task", "T-E07-F46-001", "sess-1", "route_unavailable", false)`.
- Case B: `ClaimService.Release(ctx, "task", "T-E07-F46-001", "sess-1", "completed", false)` (and `"failed"` / `""`).

**Expected Output:**
- Case A: `sess-1` row transitions `running -> prework_failed` with `ended_at` set.
- Case B: `sess-1` row transitions `running -> succeeded` with `ended_at` set.
- `sess-2` row and `run`-recorded row remain untouched (`running`).

**Negative Cases:** Releasing `sess-1` a second time MUST NOT alter the already-closed terminal row.

---

### TC-12a: Partway Review/QA Rerun with Clean Tree (AC-12, P2)

**Feature Requirement:** `REQ-F-020` (`TD-12`)  
**Acceptance Criterion:** `AC-12` (F7 — partway review rerun)  
**Technique Applied:** Decision Table + State Transition  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** See §7 `TC-12a`.  
**Preconditions:** Clean temp git repo. Subtests for (1) `feature.code_review` (declares `independent_of`) and (2) `feature.qa` (`phase: qa`, no `independent_of`). Candidates `["claude:fixture-sonnet", "codex:fixture-terra"]`. Attempt 1 writes only inside `.shark/runs/<run-id>/` and fails partway (`output_tokens = 200`); attempt 2 returns admitted `pass`.  
**Input:** `RunController.Run(ctx, "E07-F46", RunOptions{MaxDispatches: 1})`.  
**Expected Output:**
- Candidate 2 runs and completes the step (`Outcome == "completed"`).
- `step_runs` holds **2** rows: `attempt = 1` (`partway_failed`, never reopened) and `attempt = 2` (`succeeded`).
- Both attempts count as 1 dispatch against `MaxDispatches: 1`.

**Observability Evidence:** `run.stage.route_fallback` emitted between attempt 1 and attempt 2.  
**Negative Cases:** Row 1 MUST remain `partway_failed` (never updated to `running` or `succeeded`).

---

### TC-12b: Partway Review Rerun Blocked by Dirty Working Tree (AC-12, P2)

**Feature Requirement:** `REQ-F-020` (`TD-12`)  
**Acceptance Criterion:** `AC-12` (F7 — partway review rerun negative)  
**Technique Applied:** Decision Table  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** See §7 `TC-12b`.  
**Preconditions:** Clean temp git repo; `feature.code_review` with 2 candidates.  
**Input:**
- Case A: Attempt 1 modifies a tracked file (e.g. `README.md`) then fails partway.
- Case B: Attempt 1 creates an untracked file outside `.shark/runs/` (e.g. `docs/review/draft.md`) then fails partway.
- Case C: Non-review step (`task.development`, no `independent_of`, `phase: development`) fails partway even with a completely clean tree.

**Expected Output:**
- All 3 cases stop immediately (`Outcome == "failed"`), candidate 2 call count == **0**, `step_runs` holds exactly **1** row (`partway_failed`).

**Negative Cases:** Rerun MUST NOT execute when any tracked or untracked file outside the Shark run directory changed.

---

### TC-12c: Partway Review Rerun Blocked by Persisted Gate Result (`REQ-F-021` / `B120`, P2)

**Feature Requirement:** `REQ-F-021`  
**Acceptance Criterion:** `AC-12`  
**Technique Applied:** Decision Table  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability  
**Caller-Path Contract:** See §7 `TC-12c`.  
**Preconditions:** Clean temp git repo; `feature.code_review` (`gate_result_v1`) with 2 candidates; a persisted un-ingested `gatepersist` record exists for attempt 1 when attempt 1 returns a partway error.  
**Input:** `RunController.Run(ctx, "E07-F46", RunOptions{})`.  
**Expected Output:**
- Run stops without launching candidate 2 (call count == 0); persisted gate file is untouched; `step_runs` has 1 row (`partway_failed`).

**Negative Cases:** Persisted gate result MUST NOT be overwritten, deleted, or superseded by a second route.

---

### TC-13: Unrecognized Dispatcher Errors Always Stop (AC-13, P1)

**Feature Requirement:** `REQ-F-014`, `REQ-F-015`  
**Acceptance Criterion:** `AC-13` (F7 — unrecognized pauses)  
**Technique Applied:** Equivalence Partitioning + Attack-Class Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability, Reliability  
**Caller-Path Contract:** See §7 `TC-13`.  
**Preconditions:** 2-candidate class list `["claude:fixture-sonnet", "codex:fixture-terra"]`; real `ClassifyClaude`, `ClassifyCodex`, `ClassifyAgy`.  
**Input:** Table of unrecognized failures:
1. Claude exit 1 with generic stderr `"upstream connection reset"` and non-JSON stdout.
2. Codex exit 1 with `"rate limit"` lookalike embedded inside user diff output (not startup quota signature).
3. agy exit 2 with truncated JSON `{"error":`.
4. Context deadline exceeded / signal kill (`SIGKILL`).

**Expected Output:**
- Every case classifies as `failure_class = "unrecognized"` (or `invalid_output` for malformed envelope) -> `result = "partway_failed"`.
- Run stops (`Outcome == "failed"`), candidate 2 call count == **0**.

**Negative Cases:** No unrecognized error may ever trigger fallback, even if stderr vaguely resembles quota wording outside a saved fixture signature.

---

### TC-14: Once-Per-Route Ceiling & Exhaustion Reporting (AC-14, P1)

**Feature Requirement:** `REQ-F-015`, `REQ-NF-001`  
**Acceptance Criterion:** `AC-14` (F7 — once per route)  
**Technique Applied:** Boundary Value Analysis  
**ISO 25010 Characteristic(s):** Functional Suitability, Performance, Usability, Reliability  
**Caller-Path Contract:** See §7 `TC-14`.  
**Preconditions:** Subtests with 1-candidate, 3-candidate (`["claude:m1", "codex:m2", "agy:m3"]`), and 8-candidate (max list size) configs where every candidate returns a pre-work failure (`quota_exhausted`, `rejected_model`, `auth_required`). `RunOptions{MaxDispatches: 1}`.  
**Input:** `RunController.Run(ctx, key, opts)`.  
**Expected Output:**
- Each candidate's dispatcher is invoked **exactly once** (total attempts = 1, 3, 8 respectively).
- Run stops with `Outcome == "failed"` and error message naming every attempted route and its failure class.
- `step_runs` has 1, 3, or 8 `prework_failed` rows with sequential `attempt = 1..N`.
- `dispatchBudget.usedCount()` increments by **1** (not N).

**Negative Cases:** No route is retried a second time within the same step invocation; no infinite loop when all candidates fail.

---

### TC-15a: Workflow Validation — `class` Mutual Exclusion & Unknown Class (AC-15, P1)

**Feature Requirement:** `REQ-F-004`  
**Acceptance Criterion:** `AC-15` (F7 — class + model rejection)  
**Technique Applied:** Decision Table  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability  
**Caller-Path Contract:** See §7 `TC-15a`.  
**Preconditions:** Temp workflow YAML directory.  
**Input:** Workflow step configurations:
1. `class: balanced` + `model: sonnet` -> **reject** (error names step).
2. `class: balanced` + `provider: anthropic` -> **reject** (error names step).
3. `class: balanced` + `provider: anthropic` + `model: sonnet` -> **reject** (error names step).
4. `class: ultra` (unknown) -> **reject** (error names step and `"ultra"`).
5. `class: balanced` + `effort: high` -> **accept** (`workflow_validate_actions.go` emits NO empty-provider warning).
6. Legacy `provider: anthropic` + `model: sonnet` (no `class`) -> **accept**.
7. Empty `class` AND empty `provider` on `spawn_agent` -> existing warning still fires.

**Expected Output:** Exact pass/fail outcomes above from both `ValidateWorkflowForLevel` / `LoadMultiLevelWorkflowFromYAMLDir` and `shark workflow validate`; `workflow_show_action.go` (`shark workflow show-actions`) prints `Class:` when `class` is set and omits it when empty.  
**Negative Cases:** Validation errors MUST name the offending step so operators can locate it immediately.

---

### TC-15b: Workflow Validation — P2 `independent_of` Syntax & Cross-Level Existence (AC-15, `REQ-F-022`, P2)

**Feature Requirement:** `REQ-F-022`  
**Acceptance Criterion:** `AC-15`  
**Technique Applied:** Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability  
**Caller-Path Contract:** See §7 `TC-15b`.  
**Preconditions:** Temp multi-level workflow directory.  
**Input:**
1. Valid canonical 7 declarations (`spec.md` REQ-F-022 table) -> **accept**.
2. Malformed syntax `"development"` (missing `<entity>.`) or `"a.b.c"` -> **reject**.
3. Unknown entity level `"widget.development"` -> **reject**.
4. Valid level but nonexistent step `"task.no_such_step"` -> **reject** during multi-level load.
5. Legacy workflow copy omitting `independent_of` -> **accept** (yields `independence = not_required`).

**Expected Output:** Exact accept/reject results with error naming the bad step and target reference.  
**Negative Cases:** Dangling `independent_of` references MUST NOT silently pass load and disable independence at runtime.

---

### TC-16a: Three-Tier Route Precedence (`--route` > `routing.steps` > workflow) (AC-16, P1)

**Feature Requirement:** `REQ-F-009`  
**Acceptance Criterion:** `AC-16` (F7 — `--route` precedence)  
**Technique Applied:** Decision Table  
**ISO 25010 Characteristic(s):** Functional Suitability  
**Caller-Path Contract:** See §7 `TC-16a`.  
**Preconditions:** `feature.specification` has workflow `class: deep` (`claude:opus`), `.sharkconfig.json` has `routing.steps["feature.specification"] = "codex:fixture-sol"`.  
**Input:**
1. Resolve with `--route agy:fixture-neon` (and `--route fast`).
2. Resolve without `--route` (config still present).
3. Resolve without `--route` and without `routing.steps` entry.

**Expected Output:**
1. `agy:fixture-neon`, `route_source = "flag"`, `model_class = ""` (and with `--route fast`: `claude:haiku`, `route_source = "flag"`, `model_class = "fast"`).
2. `codex:fixture-sol`, `route_source = "config_step"`.
3. `claude:opus`, `route_source = "workflow_step"`, `model_class = "deep"`.

**Negative Cases:** Lower-priority sources MUST NOT leak their `model_class` when overridden by a direct route at a higher tier.

---

### TC-16b: `--route` Single-Step Scope & Non-Forwarding to Cascade Children (AC-16, `REQ-F-009`, P1)

**Feature Requirement:** `REQ-F-009`  
**Acceptance Criterion:** `AC-16`  
**Technique Applied:** State Transition  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** See §7 `TC-16b`.  
**Preconditions:** Multi-stage `RunController.Run` where Stage 1 (`research`, `balanced`) advances to Stage 2 (`specification`, `deep`) and/or triggers a cascade child run; `RunOptions{RouteOverride: "agy:fixture-neon"}`.  
**Input:** Run controller with `MaxDispatches: 3`.  
**Expected Output:**
- Stage 1 dispatches `agy:fixture-neon` (`route_source = "flag"`).
- Stage 2 resolves normally via config/workflow (`claude:opus`, `route_source = "workflow_step"`).
- Cascade child receives empty `RouteOverride` and resolves its own route normally.

**Negative Cases:** `--route` MUST NOT carry over to Stage 2 or cascade child entities.

---

### TC-17: Unknown or Missing Author Model Handling (AC-17, P2)

**Feature Requirement:** `REQ-F-024`, `REQ-F-025` (§1.4 Row 2)  
**Acceptance Criterion:** `AC-17` (F7 — unknown author)  
**Technique Applied:** Decision Table  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability, Reliability  
**Caller-Path Contract:** See §7 `TC-17`.  
**Preconditions:** `feature.approval` declares `independent_of: [task.development]`.  
**Input:**
1. Zero `step_runs` rows exist for child tasks (e.g., pre-v38 upgraded DB).
2. Only `prework_failed` rows exist for child tasks.
3. One `succeeded` row exists with `requested_model = ""` and `reported_model = ""`.
4. Mixed authors under strict multi-route config `["claude:opus", "codex:fixture-sol"]`: task 1 has known author `claude:opus`, task 2 has empty model (unknown).

**Expected Output:**
- Cases 1–3: review runs on first usable candidate; `independence = "unverified_unknown_model"`; `route_notice` states `"independence unverified"`.
- Case 4: known colliding family `claude:opus` is STILL dropped under strict enforcement; `codex:fixture-sol` runs with `independence = "unverified_unknown_model"`.

**Negative Cases:** Missing history on an upgraded v37->v38 DB MUST NOT deadlock reviews; a single unknown child MUST NOT disable filtering of known colliding families.

---

### TC-18: `--allow-same-model` Validation & Byte-Exact Persistence (AC-18, P2)

**Feature Requirement:** `REQ-F-026`  
**Acceptance Criterion:** `AC-18` (F7 — reason)  
**Technique Applied:** Boundary Value Analysis + Attack-Class Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Usability, Security  
**Caller-Path Contract:** See §7 `TC-18`.  
**Preconditions:** Colliding `--route claude:opus` on `feature.approval`.  
**Input:**
- CLI misuse: `--allow-same-model "owner ok"` WITHOUT `--route` on `shark next`, `shark run`, and `shark claim`.
- Reason BVA & attack inputs:
  - `""` (0 bytes) -> reject
  - `"x"` (1 byte) -> accept
  - 500-byte UTF-8 string (including multibyte Unicode & quotes/newlines) -> accept
  - 501-byte string -> reject
  - Invalid UTF-8 bytes (`"\xff\xfe"`) -> reject
  - Embedded NUL (`"ok\x00more"`) -> reject

**Expected Output:**
- Missing `--route` returns CLI usage error on all 3 commands before claim/dispatch.
- Rejected reasons fail loudly before claim/dispatch; accepted reasons persist **byte-exact** in `step_runs.override_reason` (`SELECT override_reason FROM step_runs` equals exact input bytes).

**Negative Cases:** Reason MUST NOT be silently truncated at 500 bytes or persisted with a NUL byte.

---

### TC-19a: Schema 37 → 38 Migration, Fresh vs. Upgraded Parity & Health Guards (AC-19, P1)

**Feature Requirement:** `REQ-F-016`, `REQ-NF-006`  
**Acceptance Criterion:** `AC-19` (F7 — migration)  
**Technique Applied:** Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability  
**Caller-Path Contract:** See §7 `TC-19a`.  
**Preconditions:** Fresh temp SQLite DB (`InitImmediateDB`) and populated v37 fixture DB upgraded via both `ApplySchemaAndMigrations` and `ApplySchemaIfNeeded`.  
**Input:** Compare `sqlite_master` entries (tables, indexes, triggers), `PRAGMA integrity_check`, `PRAGMA foreign_key_check`, `db.CheckHealth`, and `TestSchemaV37_ExhaustivenessGuards` (updated for v38).  
**Expected Output:**
- `MAX(schema_version.version) == 38`.
- Fresh v38 and upgraded v37->v38 `sqlite_master` maps are 100% identical (20 `step_runs` columns, `CHECK(result IN (...))`, `idx_step_runs_entity_step`, partial index `idx_step_runs_running_session`, and `step_runs_cascade_delete_*` triggers).
- Re-running `ApplySchemaAndMigrations` is idempotent; `ApplySchemaIfNeeded` returns `applied = false` on healthy v38.
- `health_table_shapes.go` includes `step_runs` and passes health validation.
- Mid-migration failure rolls back the entire v38 transaction cleanly (`txMigration`).

**Negative Cases:** Migration MUST NOT modify or backfill pre-existing `work_sessions` or `entity_history` rows.

---

### TC-19b: Schema 38 Turso / `sqld` Dual-Backend Parity (AC-19, P1)

**Feature Requirement:** `REQ-F-016`  
**Acceptance Criterion:** `AC-19`  
**Technique Applied:** Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability, Portability  
**Caller-Path Contract:** See §7 `TC-19b`.  
**Preconditions:** Existing `internal/db/dual_backend_sqld_test.go` ephemeral `sqld` harness.  
**Input:** Initialize fresh v38 and upgrade populated v37->v38 over `sqld`, then exercise `steprun.Repository` insert, guarded finish, and batched hierarchy query.  
**Expected Output:** Zero DDL errors, identical table/index/trigger parity, and working CRUD/query over `sqld`.  
**Negative Cases:** Partial index `WHERE result = 'running'` and `CHECK` constraint MUST NOT use SQLite syntax unsupported by `sqld`.

---

### TC-19c: `step_runs` Cascade Delete Triggers Across All Entity Types (AC-19, `TD-05`, P1)

**Feature Requirement:** `REQ-F-016` (`TD-05`)  
**Acceptance Criterion:** `AC-19`  
**Technique Applied:** Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability  
**Caller-Path Contract:** See §7 `TC-19c`.  
**Preconditions:** Fresh v38 SQLite DB with one parent entity and matching `step_runs` row for each cascade-eligible entity type (`task`, `feature`, `epic`, `bug`, `change`, `tech_debt`, `sprint`, `question`), plus an unrelated entity's `step_runs` row.  
**Input:** Delete each parent entity row.  
**Expected Output:** Each parent delete cascades and removes its matching `step_runs` rows while leaving unrelated entities' `step_runs` rows intact.  
**Negative Cases:** Re-creating a deleted entity key MUST NOT inherit stale `step_runs` rows from before deletion.

---

### TC-SR-01..04: Closed Lifecycle State-Space Coverage — `step_runs.result` (§1.3, P1/P2)

*Per `skills/quality/workflows/state-space-coverage.md` ("Technique selection from state shape"), this dedicated state-transition suite covers every value, legal transition, cross-entity axis, invalid transition, recovery path, and state-addition regression for `step_runs.result`.*

#### TC-SR-01: All Values & Legal Transitions (`step_runs.result`)
- **Feature Requirement:** `REQ-F-017`, `REQ-F-018`, `spec.md` §1.3
- **Acceptance Criterion:** `AC-06`, `AC-07`, `AC-08`, `AC-11`, `AC-19`
- **Technique Applied:** State Transition | **ISO 25010:** Functional Suitability, Reliability
- **Caller-Path Contract:** See §7 `TC-SR-01..04`.
- **Preconditions:** Fresh v38 temp SQLite DB with `steprun.Repository`.
- **Input:** Insert 5 rows (`result = "running"`): finish row 1 -> `succeeded`, row 2 -> `prework_failed`, row 3 -> `partway_failed` via `Finish`; finish row 4 via `FinishBySession` (`outcome = "completed"`) -> `succeeded`; finish row 5 via `FinishBySession` (`outcome = "route_unavailable"`) -> `prework_failed`.
- **Expected Output:** All 5 start as `running` with `ended_at IS NULL`; all 5 reach their exact terminal states with `ended_at IS NOT NULL`.
- **Negative Cases:** `ended_at` MUST remain `NULL` while `result = 'running'`.

#### TC-SR-02: Invalid Transitions & Terminal Immutability (`step_runs.result`)
- **Feature Requirement:** `spec.md` §1.3
- **Acceptance Criterion:** `AC-19`, `AC-12`
- **Technique Applied:** State Transition | **ISO 25010:** Functional Suitability, Reliability, Security
- **Caller-Path Contract:** See §7 `TC-SR-01..04`.
- **Preconditions:** Rows already in each terminal state (`succeeded`, `prework_failed`, `partway_failed`).
- **Input:**
  1. Call `Finish` attempting to transition each terminal row to another value (including back to `running`).
  2. Attempt `Insert` or raw SQL `UPDATE` with `result = "invalid_state"` or `result = ""`.
  3. Trigger a P1 pre-work fallback and P2 review rerun after failure.
- **Expected Output:**
  1. Guarded `WHERE id = ? AND result = 'running'` updates 0 rows, logs at `DEBUG` level, and preserves original `result`, `failure_class`, and `ended_at`.
  2. SQLite `CHECK(result IN ('running','succeeded','prework_failed','partway_failed'))` rejects the statement.
  3. Fallback/rerun inserts a new row (`attempt = 2`) and never reopens row 1.
- **Observability Evidence:** `DEBUG` log emitted on 0-row guarded no-op.
- **Negative Cases:** Terminal rows MUST NEVER change `result` after closing.

#### TC-SR-03: Cross-Entity Author Axis & State-Addition Regression (`step_runs.result`)
- **Feature Requirement:** `REQ-F-023`, `spec.md` §1.3
- **Acceptance Criterion:** `AC-19`, `AC-23`
- **Technique Applied:** State Transition + Contract Surface Enumeration | **ISO 25010:** Functional Suitability, Reliability, Maintainability
- **Caller-Path Contract:** See §7 `TC-SR-01..04`.
- **Preconditions:** Fresh v38 temp SQLite DB with 4 sibling tasks under one feature, one `step_runs` row per task covering all 4 states (`running`, `succeeded`, `partway_failed`, `prework_failed`).
- **Input:** (1) Call `ListAuthorsForHierarchy` for the parent feature; (2) run state-addition exhaustiveness guard comparing `models.AllStepRunResults()`, `sqlite_master` `CHECK` clause, and author-query classification map.
- **Expected Output:** (1) Returns exactly the 3 non-`prework_failed` rows (proving crash-left `running` and `partway_failed` count conservatively as authored work, while `prework_failed` does not); (2) exhaustiveness test passes only when all 3 places declare the exact same 4-element set with no default catch-all.
- **Negative Cases:** Adding a 5th `step_runs.result` value without updating DDL and author classification MUST fail the regression guard.

#### TC-SR-04: Persistence Failure & Recovery Behavior (`step_runs.result`)
- **Feature Requirement:** `REQ-F-017`, `spec.md` §1.3
- **Acceptance Criterion:** `AC-06`, `AC-08`
- **Technique Applied:** State Transition (Failure/Recovery) | **ISO 25010:** Reliability, Usability
- **Caller-Path Contract:** See §7 `TC-SR-01..04`.
- **Preconditions:** `RunController.Run` with injectable mock `StepRunRepository`.
- **Input:** (1) `Insert` returns DB error; (2) `Insert` succeeds and dispatcher returns admitted `pass`, then `Finish` returns DB error.
- **Expected Output:** (1) Stage fails BEFORE `AgentDispatcher.Dispatch` is called (0 subprocesses spawned); (2) warning written to stderr naming entity/step/error, `RunResult.Outcome` stays `"completed"`, and workflow advances normally.
- **Observability Evidence:** Stderr warning emitted in Case 2; zero bytes written to stdout.
- **Negative Cases:** Case 1 MUST NOT dispatch any worker without a recorded `step_runs` row; Case 2 MUST NOT flip a completed stage to `failed`.

---

### TC-20a: Unconditional `model_class` Injection & Byte-Identical Shipped Goldens (AC-20, `E07-F47` Seam, P1)

**Feature Requirement:** `REQ-F-011`, `REQ-NF-003`  
**Acceptance Criterion:** `AC-20`  
**Technique Applied:** Contract Surface Enumeration + Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility  
**Caller-Path Contract:** See §7 `TC-20a`.  
**Preconditions:** Full shipped prompt corpus under `internal/sharkdata/default_data/prompts/`.  
**Input:**
1. Run `TestRenderedPromptsGolden` with `vars["model_class"] = ""`, `"deep"`, `"balanced"`, `"fast"`.
2. Drive `populateNextAction` (`shark next`) and `RunController.stageVars`/`stageAction` (`shark run`) for: (a) class-routed step (`deep`), (b) direct `--route agy:fixture-neon` (`""`), and (c) non-dispatch action (`advance_status` / `pause`, `""`).

**Expected Output:**
- Every shipped prompt renders **byte-for-byte identically** (same `prompt_sha256`) to pre-change `.golden` files.
- `vars` ALWAYS contains key `"model_class"` in all 3 cases (`"deep"`, `""`, `""`), injected BEFORE template rendering.
- `next_run_harness_parity_test.go` verifies `shark next` and `shark run` produce identical rendered prompts for the same route/class.

**Negative Cases:** Key `"model_class"` MUST NEVER be missing from `vars` on direct routes or non-dispatch actions.

---

### TC-20b: Template Helper Functions (`isDeep`, `isBalanced`, `isFast`, `isAgy`) (AC-20, `E07-F47` Seam, P1)

**Feature Requirement:** `REQ-F-011`  
**Acceptance Criterion:** `AC-20`  
**Technique Applied:** Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility  
**Caller-Path Contract:** See §7 `TC-20b`.  
**Preconditions:** Real `templates.NewOrchestratorRenderer` with test template using `{{if isDeep .model_class}}D{{end}}{{if isBalanced .model_class}}B{{end}}{{if isFast .model_class}}F{{end}}{{if isAgy .harness}}A{{end}}` (matching the `strings.EqualFold` pattern of `isClaude`/`isCodex` in `internal/templates/orchestrator_funcs.go`).  
**Input:** Matrix of `model_class` ∈ `{"deep", "balanced", "fast", "", "DEEP"}` and `harness` ∈ `{"agy", "AGY", "claude", "codex", ""}`.  
**Expected Output:**
- Each helper matches case-insensitively via `strings.EqualFold` (mirroring `isClaude`/`isCodex`: `"deep"` and `"DEEP"` -> `true` for `isDeep`; `"agy"` and `"AGY"` -> `true` for `isAgy`) and returns `false` for `""` or non-matching strings without any `text/template` type error.

**Negative Cases:** Rendering `{{if isDeep .model_class}}` with `model_class = ""` MUST NOT error with `"invalid value; expected string"`.

---

### TC-21a: `routing` Config & Route Syntax Boundary/Attack Validation (AC-21, `REQ-F-003`, `REQ-F-006`, P1)

**Feature Requirement:** `REQ-F-003`, `REQ-F-006`, `REQ-NF-001`, `REQ-NF-002`  
**Acceptance Criterion:** `AC-21`  
**Technique Applied:** Boundary Value Analysis + Attack-Class Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Performance, Security  
**Caller-Path Contract:** See §7 `TC-21a`.  
**Preconditions:** Temp `.sharkconfig.json` loaded via `config.NewManager(path).Load()` followed by `cfg.Routing()` (no second disk read).  
**Input:** Table of valid and invalid `routing` blocks:
- **List length BVA:** `0` routes (reject), `1` route (accept), `8` routes (accept), `9` routes (reject).
- **Model length BVA:** `0` chars `"claude:"` (reject), `1` char `"claude:x"` (accept), `128` chars (accept), `129` chars (reject).
- **Syntax/Attack:** whitespace `"claude:son net"`, tab/newline, NUL byte `"claude:a\u0000b"`, extra colon `"claude:a:b"`, unknown launcher `"gemini:pro"`, bare launcher `"claude"` in `routing.classes` or `routing.steps` (reject — bare launcher is legacy-step-only per `REQ-F-003`), duplicate route within one class list (reject), unknown class key `"routing.classes.turbo"` (reject), unknown top-level member `"routing.extra"` (reject), malformed step key `"development"` or `"bad.step"` (reject), wrong JSON type `"routing.classes.deep": "claude:opus"` (reject).

**Expected Output:** Every invalid case returns an error naming the exact offending JSON path (e.g. `routing.classes.deep[1]`, `routing.steps.bad_key`). Valid cases parse cleanly with zero extra filesystem reads.  
**Negative Cases:** No invalid field may be silently dropped or defaulted.

---

### TC-21b: On-Demand Parse Failure Isolation (`TD-03`, AC-21, P1)

**Feature Requirement:** `REQ-F-007` (`TD-03`)  
**Acceptance Criterion:** `AC-21`  
**Technique Applied:** Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability, Reliability  
**Caller-Path Contract:** See §7 `TC-21b`.  
**Preconditions:** Temp `.sharkconfig.json` with malformed `routing.classes.deep = ["claude:opus", "badlauncher:x"]`.  
**Input:** Invoke:
- Route-resolving commands: `shark next <key>`, `shark run <key>`, `shark claim <key> --route deep`, `shark admin routes`.
- Non-routing commands: `shark list`, `shark admin config` (or `shark get <key>`), `shark claim <key>` (without `--route`).

**Expected Output:**
- All 4 route-resolving commands fail BEFORE any claim or dispatch with an error containing `routing.classes.deep[1]`.
- `shark list`, `shark admin config`, and plain `shark claim` succeed so the operator can inspect/fix the config.

**Negative Cases:** Malformed `routing` MUST NOT brick `shark admin config` or leave a leaked claim on `shark run`.

---

### TC-22: Independence Decision Table (`2A-degrade` vs. Strict) (AC-22, P2)

**Feature Requirement:** `REQ-F-022`, `REQ-F-024`, `REQ-F-025` (§1.4 Rows 1, 6, 7; `R-2026-12-28-03` D2)  
**Acceptance Criterion:** `AC-22`  
**Technique Applied:** Decision Table (complete §1.4 coverage)  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability, Reliability, Security  
**Caller-Path Contract:** See §7 `TC-22`.  
**Preconditions:** Feature `E07-F46` has child `task.development` rows authored by `claude:sonnet`.  
**Input:**
1. **Row 6 (stock single shipped route collides):** No `routing` block; resolve & run `feature.approval` (`balanced` -> `["claude:sonnet"]`).
2. **Row 4 (2-route same family -> strict pause):** `routing.classes.balanced = ["claude:sonnet", "claude:sonnet-alt"]`; resolve & run `feature.approval`.
3. **Row 4 (project single-route `TD-09` -> strict pause):** `routing.steps["feature.approval"] = "claude:sonnet"` (or `routing.classes.balanced = ["claude:sonnet"]`); resolve & run `feature.approval`.
4. **Row 4 (`--route` collision -> strict pause):** Stock config + `--route claude:sonnet` (without `--allow-same-model`).
5. **Row 7 (stock single shipped route, non-colliding author):** Child `task.development` authored by `codex:fixture-terra`; stock `feature.approval` (`["claude:sonnet"]`).
6. **Row 1 (no `independent_of`):** `feature.qa` (no `independent_of`) after Sonnet tasks.

**Expected Output:**
1. Runs `claude:sonnet`; `independence = "unverified_single_route"`; `route_notice = "independence unverified (single-route config)"`.
2. Pauses with `no_independent_route`; 0 dispatches, 0 `step_runs` rows.
3. Pauses with `no_independent_route` (`TD-09` strict for project config).
4. Pauses with `no_independent_route` (strict for explicit `--route`).
5. Runs `claude:sonnet`; `independence = "verified"`, `route_notice = ""`.
6. Runs `claude:sonnet`; `independence = "not_required"`, `route_notice = ""`.

**Negative Cases:** Stock out-of-the-box config MUST NOT pause `feature.approval`; multi-route config MUST NOT silently degrade to `unverified_single_route`.

---

### TC-23: Single Batched Hierarchy Author Query (`TD-299`, AC-23, P2)

**Feature Requirement:** `REQ-F-023`, `REQ-NF-001` (`TD-299`)  
**Acceptance Criterion:** `AC-23`  
**Technique Applied:** Boundary Value Analysis + Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Performance, Reliability, Security, Portability  
**Caller-Path Contract:** See §7 `TC-23`.  
**Preconditions:** Temp SQLite DB wrapped with `dsnOpenConnector` / `interceptConn` (`queries *atomic.Int64`). Seed 1 epic (`E99`) with **3 features** × **20 tasks** = **60 tasks**, each with `step_runs` rows across multiple steps/results (including `prework_failed`, `partway_failed`, `running`, `succeeded`), plus a separate unrelated epic (`E98`) with its own tasks.  
**Input:**
1. Call `repo.ListAuthorsForHierarchy(ctx, models.EntityTypeEpic, "E99", []string{"task.development"})`.
2. Call `repo.ListAuthorsForHierarchy(ctx, models.EntityTypeFeature, "E99-F01", []string{"task.development"})`.
3. Call `repo.ListAuthorsForHierarchy(ctx, models.EntityTypeBug, "B999", []string{"bug.development"})`.
4. Run `EXPLAIN QUERY PLAN` on the exact SQL query.

**Expected Output:**
- Query counter increments by **exactly 1** for each call (NOT 60 or 63).
- Epic query returns authors from all 60 tasks under `E99` (excluding `prework_failed` and excluding `E98` tasks).
- Feature query returns authors from only `E99-F01`'s 20 tasks.
- `EXPLAIN QUERY PLAN` uses `idx_step_runs_entity_step` (no `UPPER(entity_key)` function call preventing index seek).
- Parameterized bindings only (no string-concatenated key interpolation).

**Negative Cases:** `queryCount > 1` or `SCAN step_runs` without index seek fails `TC-23`.

---

### TC-24a: Cross-Epic X-07 Canary Non-Regression (AC-24, P1)

**Feature Requirement:** `REQ-NF-003` (`TD-11`, **X-07**)  
**Acceptance Criterion:** `AC-24`  
**Technique Applied:** Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility  
**Caller-Path Contract:** See §7 `TC-24a`.  
**Preconditions:** Freshly built `shark` binary with Phase 1 (and again with Phase 2) changes.  
**Input:** Execute unmodified `bench/scripts/canary-runsurface.sh`.  
**Expected Output:** Exit code 0; `RunResult` and `StageLog` JSON field sets, transcript capture, and `--workdir` agent cwd match the pinned v1 contract with zero diffs.  
**Negative Cases:** Any added/renamed field in `RunResult` or `StageLog` MUST fail the canary.

---

### TC-24b: Cross-Epic X-08 Stdout Purity Non-Regression (AC-24, P1)

**Feature Requirement:** `REQ-NF-003`, `REQ-NF-004` (**X-08**)  
**Acceptance Criterion:** `AC-24`  
**Technique Applied:** Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility  
**Caller-Path Contract:** See §7 `TC-24b`.  
**Preconditions:** Repository test suite.  
**Input:** Run:
```bash
go test -v ./tests/contracts -run TestTC002_X08StdoutPurity
go test -v ./internal/cli/commands -run TestTC002_X08StdoutPurityRuntimeHalf
```
Plus execute `RunController.Run` with fallback + stderr progress + `obs.Enabled = true` and verify `outputRunResult` emits exactly one valid JSON `RunResult` object to stdout with `io.EOF` on second `Decode`.  
**Expected Output:** Both tests pass unchanged; 0 route/fallback bytes appear on stdout.  
**Negative Cases:** Any `fmt.Print*` writing route info to `os.Stdout` inside `run.go` MUST be rejected by `TestTC002_X08StdoutPurity`.

---

### TC-25: Host-Portable Shark Rider Documentation Contract (AC-25, `E07-F48` Seam, **X-11**, P1)

**Feature Requirement:** `REQ-F-027`  
**Acceptance Criterion:** `AC-25`  
**Technique Applied:** Content-Only Direct-File Contract Check + Human Policy Wording Review  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Usability, Portability  
**Caller-Path Contract:** `content-only` — direct-file test entrypoints `internal/config/shark_rider_contract_test.go` and `internal/cli/commands/b075_lease_documentation_test.go` reading `skills/shark-rider/verbs/run.md` and `skills/shark-rider/context/host-adapter-contract.md` from disk (no simulated prose state machines per Prompt-Only rule).  
**Preconditions:** Updated `skills/shark-rider/verbs/run.md` and `skills/shark-rider/context/host-adapter-contract.md`.  
**Input:** Run existing + extended Rider contract tests and inspect local file references + policy wording against `REQ-F-027`.  
**Expected Output:**
- Neither file contains the legacy "Codex fallback" branch or instructions to write manual route-metadata notes.
- Edited passages contain zero occurrences of `$CLAUDE_SID` (replaced by host-neutral session placeholder).
- Both files document `--route`, `fallback_routes`, `route_unavailable`, Branch A (host-native subagent only when `response.launcher` matches host CLI), Branch B (`shark run --once`), and keep `agy` scoped as a dispatched worker CLI (not claiming `agy` host-adapter conformance).
- `go test ./internal/config -run TestSharkRider` and `go test ./internal/cli/commands -run TestB075` pass.

**Negative Cases:** Reintroducing `$CLAUDE_SID` or manual "Codex fallback" in edited passages fails the contract test.

---

### TC-26a & TC-26b: `internal/modelclass` Leaf Package & Roster `D-008` Guard (AC-26, P1)

**Feature Requirement:** `REQ-F-001` (`TD-01`)  
**Acceptance Criterion:** `AC-26`  
**Technique Applied:** Equivalence Partitioning + Contract Surface Enumeration  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Maintainability  
**Caller-Path Contract:**
- `TC-26a`: `internal — function under test is the production entrypoint` (stdlib-only leaf package `internal/modelclass`) + `go/parser` import check verifying zero non-stdlib imports.
- `TC-26b`: `sharkdata.Validate` / `validateSharkAttackRoster` in `internal/sharkdata/validate_refs.go` (production caller).

**Input:**
- `TC-26a`: `modelclass.All()`, `modelclass.IsValid` over `{"deep", "balanced", "fast", "", "DEEP", "medium", "frontier"}`.
- `TC-26b`: Temp `shark-data` roster with valid (`deep`/`balanced`/`fast`) and invalid (`turbo`) `capability_profile` values; source check on `internal/sharkdata/validate_refs.go`.

**Expected Output:**
- `modelclass.All()` returns `["deep", "balanced", "fast"]`; `IsValid` accepts only those 3 exact lowercase strings; package imports stdlib only.
- `validate_refs.go` imports `internal/modelclass` (no duplicate `sharkAttackValidCapabilityProfiles` map), accepts valid profiles, rejects `"turbo"`, and retains the `D-008` non-authority comment.

**Negative Cases:** Any non-stdlib import in `internal/modelclass` or removal of the `D-008` comment fails `TC-26a`/`TC-26b`.

---

### TC-27: Bug `gate_result_v1` Claude Text-Mode Preservation (`TD-08`, AC-27, P1)

**Feature Requirement:** `REQ-F-017` (`TD-08`)  
**Acceptance Criterion:** `AC-27`  
**Technique Applied:** Equivalence Partitioning  
**ISO 25010 Characteristic(s):** Functional Suitability, Compatibility, Reliability  
**Caller-Path Contract:** See §7 `TC-27`.  
**Preconditions:** Bug entity at a `gate_result_v1` step routed to `claude:sonnet`.  
**Input:** `ClaudeDispatcher.BuildCommand` + `ClaudeDispatcher.Dispatch` (fixture emitting raw `worker-control` JSON text) inside `RunController.Run`.  
**Expected Output:**
- Command includes `--output-format text` (unchanged from pre-feature `claudeOutputFormat`).
- `step_runs` row records `launcher = "claude"`, `requested_model = "sonnet"`, `reported_model = ""`, `output_tokens = NULL`, `result = "succeeded"`.
- If this step fails with a generic error (no pre-execution signature), `output_tokens` is unknown (`nil`), so it classifies as `partway_failed` and stops safely.

**Negative Cases:** Bug `gate_result_v1` MUST NOT switch to `--output-format json` or fabricate a `0` token count.

---

## 9. Integration Scenarios

*Parent epic `E07` has no `uat-plan.md`; each scenario below traces directly to `feature.md` Acceptance Checks 1–11, `R-2026-12-28-03`, and `X-07`/`X-08`/`X-11`.*

| Scenario | Interacting Components | Boundary Assertions | Traces To |
|---|---|---|---|
| **IS-1: Resolve → Render → Dispatch → Provenance (P1)** | `config.Config.Routing()` → `services.RouteService` → `routing.Resolve` → `templates.OrchestratorRenderer` → `RunController` → `AgyDispatcher`/`ClaudeDispatcher`/`CodexDispatcher` → `steprun.Repository` | Route resolves BEFORE template render (`vars["model_class"]` visible to template); prompt rendered once and reused across pre-work fallback attempts; `step_runs` records every attempt in order; `slog` and stderr carry route/fallback events while stdout stays pure JSON. | Checks 1–6, 8; `X-07`, `X-08`, `E07-F47` |
| **IS-2: Pre-Claim Preflight → Lease → Controller Handoff (P1/P2)** | `run_leases.go` (`acquireRunLeaseForRunnableAction`, `preflightActionRouteBeforeClaim`) → `RouteService` → `ClaimService` → `RunController` | Missing-CLI candidate 1 falls through to usable candidate 2 pre-claim; all-missing fails pre-claim (0 claims); P2 strict independence block pauses pre-claim (0 claims, 0 `step_runs` rows); cascade children share `controllerDeps.Router` without inheriting parent `--route`. | Checks 4, 6, 10; `AC-16b` |
| **IS-3: Host Rider Loop (`next` → `claim --route` → `release`) (P1)** | `next_resolve.go` / `next_action.go` → `claim.go` → `ClaimService` → release hook → `RouteService` → `steprun.Repository` | `shark next --json` emits `route`, `launcher`, `model_class`, `fallback_routes`; `shark claim --route claude:sonnet --harness claude --harness-model opus` records `sonnet` (never `opus`); `shark release --outcome route_unavailable` marks row `prework_failed`, allowing Rider to retry next fallback route; normal release marks `succeeded`. | Check 11; `X-11`, `E07-F48` |
| **IS-4: End-to-End P2 Hierarchy Independence Over Real SQLite (P2)** | Schema v38 SQLite DB → `steprun.Repository` (`Insert`, `Finish`, `ListAuthorsForHierarchy`) → `RouteService` → `routing.Resolve` (`family.go`, `independence.go`) → `RunController` | Seed epic → features → tasks in real temp SQLite; record `task.development` runs (`succeeded`, `partway_failed`, `running`, `prework_failed`); verify single-SQL author fetch drives `feature.approval` and `epic.integration_review` across `verified`, `unverified_single_route`, `unverified_unknown_model`, `no_independent_route` pause, and `--allow-same-model` override; verify deleting a task cascades its `step_runs` rows. | Checks 9, 10; `AC-19`, `AC-22`, `AC-23` |
| **IS-5: P2 Partway Review Rerun vs. `B120` Gate-Persist & Dirty-Tree Guards (P2)** | `RunController` (`controller_route.go`) → `review_status.go` (`filterReviewStatus`, `untrackedOutsideRunner`) → `gatepersist` → `steprun.Repository` | Review/QA step failing partway on clean tree (or run-dir-only writes) inserts `attempt = 2` on next route; dirty file outside run dir or pre-existing persisted gate file aborts rerun cleanly. | `AC-12`, `REQ-F-020`, `REQ-F-021`, `R-2026-12-28-01` |

---

## 10. Test Infrastructure

### 10.1 Project Testing Rules & Quality Limits
- **Testing Golden Rule (`.claude/rules/testing/architecture.md`):** ONLY `internal/db/*_test.go` and `internal/repository/steprun/*_test.go` (plus the single DB integration test in `IS-4`) may open a real SQLite/`sqld` database (always in `t.TempDir()` or cleaned up via `defer`). ALL `internal/routing`, `internal/modelclass`, `internal/config`, `internal/services`, `internal/runner`, `internal/templates`, and `internal/cli/commands` tests MUST use mocks / in-memory stubs.
- **File & Function Limits (`docs/architecture/coding-standards.md`):** Every new or modified test file MUST stay `<= 500` lines, every test function `<= 50` lines (`funlen`), cyclomatic complexity `<= 10` (`gocyclo`), nesting depth `<= 4`. Split large test suites into focused `<= 500`-line files (e.g., `route_service_test.go`, `route_service_independence_test.go`, `controller_route_test.go`, `controller_route_rerun_test.go`).
- **Mandatory Quality Gate (`CLAUDE.md`):**
  ```bash
  make check-file-length BASELINE="${BASELINE:-$(git merge-base HEAD main 2>/dev/null || git merge-base HEAD origin/main)}" && make fmt && make vet && make lint && make test
  ```

### 10.2 Existing Test Files & Patterns to Reuse / Update

| File Path | Action | Pattern / Role |
|---|---|---|
| `internal/config/workflow/canonical_provider_test.go` | **Update (P1)** | Update `assertDispatchActionsSetProvider` to assert resolved route; update `TestCanonicalVerificationStepsUseClaude` to resolve the 6 `CC-056` gates and assert `anthropic`/`sonnet`/`high` (`R-2026-12-28-03`). |
| `internal/runner/rework_matrix_test.go` & `rework_routes_test.go` | **Update (P1)** | Keep `reworkBaselineTuples` values unchanged; resolve each step's route before comparing tuples. |
| `internal/cli/commands/next_golden_test.go` | **Extend (P1)** | Add `"model_class": ""` (and class values) alongside `HarnessIdentity.Vars()` to prove shipped golden prompts remain byte-identical (`TC-20a`). |
| `internal/cli/commands/next_run_harness_parity_test.go` | **Extend (P1)** | Reuse `parityDispatcher` + `renderViaRunController` pattern for `shark next` vs. `shark run` route & `.model_class` parity (`TC-04a`, `TC-20a`). |
| `internal/runner/codex_dispatcher_exec_test.go` & `claude_dispatcher_test.go` | **Pattern (P1)** | Mirror `cmdFactory` + `lookPathFunc` test-helper subprocess pattern for `agy_dispatcher_test.go` and `claude_envelope_test.go`. |
| `internal/db/v37_cutover_test.go` | **Update & Reuse (P1)** | Add `step_runs` to `TestSchemaV37_ExhaustivenessGuards` (or v38 counterpart); reuse `assertMasterMapsIdentical`, `openUpgradedV36ViaSeam` pattern (with v37 fixture), and `dsnOpenConnector` / `interceptConn` query counter for `TC-23`. |
| `internal/db/dual_backend_sqld_test.go` | **Extend (P1)** | Verify Schema 38 fresh vs. upgraded parity over ephemeral `sqld` (`TC-19b`). |
| `internal/config/shark_rider_contract_test.go` & `internal/cli/commands/b075_lease_documentation_test.go` | **Update (P1)** | Verify Rider `--route`, `fallback_routes`, `route_unavailable`, removal of Codex fallback, and absence of `$CLAUDE_SID` in edited passages (`TC-25`). |
| `tests/contracts/e40_i03_liveness_contract_test.go` & `internal/cli/commands/run_stdout_purity_test.go` | **Run unchanged (P1/P2)** | X-08 stdout purity non-regression (`TC-24b`). |
| `bench/scripts/canary-runsurface.sh` | **Run unchanged (P1/P2)** | X-07 `RunResult`/`StageLog` non-regression (`TC-24a`). |
| `internal/repository/worksession/analytics_test.go` | **Pattern (P1)** | Mirror co-located repository test setup/cleanup for `internal/repository/steprun/repository_test.go`. |

### 10.3 New Test Fixtures & Helpers Needed

| Artifact | Purpose |
|---|---|
| `internal/runner/testdata/launchers/claude/*.json` | Saved, redacted real Claude CLI outputs: success with multi-model `modelUsage`, tie `modelUsage`, absent `modelUsage`, usage-limit 0-token error, partway error (`output_tokens > 0`), auth error. |
| `internal/runner/testdata/launchers/codex/*.txt` | Saved, redacted real Codex CLI outputs: startup quota error, rejected model, auth error, unrecognized mid-turn error. |
| `internal/runner/testdata/launchers/agy/*.{json,txt}` | Saved, redacted real `agy` CLI outputs: legacy narration success, strict `gate_result_v1` success, prose-wrapped `gate_result_v1` (negative), exit 3 quota JSON, exit 1 unknown model, exit 1 unsupported effort (`xhigh` on Carbon), auth error. |
| `internal/services/mock_step_run_repo_test.go` (or in `route_service_test.go`) | In-memory mock implementing `StepRunRepository` for `services`, `runner`, and `cli/commands` tests (supports error injection for `TC-SR-04` and records all calls for assertions). |
| Query-counting `sql.OpenDB` wrapper in `internal/repository/steprun/repository_test.go` | Mirrors `dsnOpenConnector`/`interceptConn` from `internal/db/v37_cutover_test.go` to enforce exact `queries == 1` in `TC-23`. |

---

## 11. Test-Plan Red-Team (Step 7.5)

**Test-plan red-team: FAILED — both independent review CLIs hit account usage/quota limits during Step 7.5 execution (non-blocking per `workflows/test-planning.md` Step 7.5).**

- **Primary (Claude CLI — `claude -p --model sonnet --effort high --tools "Read,Grep,Glob" --strict-mcp-config ...`):** FAILED (`You've hit your weekly limit · resets Dec 31, 2am (America/Chicago)`).
- **Fallback (Codex CLI — `codex exec -s read-only -c model_reasoning_effort=high --skip-git-repo-check -`):** FAILED (`ERROR: You’ve hit your usage limit. ... try again at 11:34 PM.`).
- **Self-Audit Corrections Applied (before approval):**
  1. Corrected `TC-02` step counts to match `spec.md` §2.7 exactly (`23` balanced, `3` deep, `5` fast, `2` question = `33` steps total).
  2. Verified `internal/templates/orchestrator_funcs.go` directly (`isClaude`/`isCodex` use `strings.EqualFold` on `.harness`) and aligned `TC-20b` assertions to match.
  3. Added explicit `fable` Claude-tier family check in `TC-09` (`REQ-F-024`), `shark plan` read-only check in `TC-04b`, and `workflow_show_action.go` `Class:` rendering check in `TC-15a`.
  4. Expanded `TC-SR-01..04` into full Step 6 structured test cases covering all 4 closed `step_runs.result` values, invalid transitions, recovery, and state-addition regression.

---

## 12. Recommendations & Delivery Exit Checklist

- **Phase 1 (PR 1 — Route):** Must pass `TC-01`..`TC-04c`, `TC-05a`, `TC-05b` (manual smoke), `TC-06a`, `TC-06b`, `TC-07`, `TC-08`, `TC-11a`, `TC-11b`, `TC-13`, `TC-14`, `TC-15a`, `TC-16a`, `TC-16b`, `TC-19a`..`TC-19c`, `TC-SR-01`..`TC-SR-04` (P1 subset), `TC-20a`, `TC-20b`, `TC-21a`, `TC-21b`, `TC-24a`, `TC-24b`, `TC-25`, `TC-26a`, `TC-26b`, `TC-27`, plus full quality gate.
- **Phase 2 (PR 2 — Trust, starts after PR 1 merges):** Must pass `TC-09`, `TC-10`, `TC-12a`..`TC-12c`, `TC-15b`, `TC-17`, `TC-18`, `TC-22`, `TC-23`, `TC-SR-03` (P2 author-query axis), `IS-4`, `IS-5`, plus full P1 non-regression and quality gate.
- [x] Ready for task generation & development (all 28 ACs and 27 functional + 6 non-functional requirements covered with ISTQB techniques, ISO 25010 matrix, observability design, caller-path contracts, state-space coverage, and X-07/X-08/X-11 cross-epic validation; external Step 7.5 CLI quota failure logged as non-blocking gap above)
