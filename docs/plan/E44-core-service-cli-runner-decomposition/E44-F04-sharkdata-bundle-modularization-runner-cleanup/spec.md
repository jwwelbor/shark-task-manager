---
feature_key: E44-F04
epic_key: E44
title: sharkdata Bundle Modularization & Runner Cleanup — Specification
last_updated: 2026-12-23
---

# E44-F04 Specification: sharkdata Bundle Modularization & Runner Cleanup

## Upstream Context & Critical-Path Guard

- **Business context & epic goals:** See [epic.md](../epic.md) §1–§2 (#4, #5) and §6 (`UAT-04`, `UAT-05`).
- **System architecture & ADRs:** See [architecture.md](../architecture.md) §1, §2 (ADR-007), and §3.4.
- **Research report & verified inventory:** See [research-report.md](research-report.md) (schema v2, `rigor: complex`).
- **Schema boundary:** **Zero database schema changes, zero new tables, zero new migrations.** `CurrentSchemaVersion` remains `37` (`E43` `X-15`).
- **Product critical-path guard (advisory — missing files do not block):**
  - `unresolved prerequisite: docs/product/D01-vision-statement.md missing`
  - `unresolved prerequisite: docs/product/D02-success-criteria.md missing`
  - `unresolved prerequisite: docs/plan/product-delivery-roadmap.md missing`
  - `unresolved prerequisite: docs/plan/product-critical-path.md missing`

## Requirements

Incremental over [epic.md](../epic.md) §2 #4/#5, §6 `UAT-04`/`UAT-05`, and [uat-plan.md](../uat-plan.md) `UAT-04`/`UAT-05`.

### Functional Requirements

- **REQ-F-001 (`internal/sharkdata/` 5-File Split, `question.yaml` Validation, `shark admin validate-data` Exit Code & Constant Deduplication — `CONTRACT-F04-001`):**
  1. Delete `internal/sharkdata/embed.go` (`1,553` LOC) and split it into exactly **5 cohesive files**, each strictly `<= 400` LOC with `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4`, `0` `//nolint`, and `0` `internal/*` imports:
     - `internal/sharkdata/embed_fs.go` (`<= 400` LOC): `//go:embed`, `SharkDataDirName`, `embeddedFS`, `embedRootDir`, `walkEmbedded`, `Init`/`InitAt`/`Upgrade`/`UpgradeAt` (decompose `UpgradeAt`), copy/resolve helpers.
     - `internal/sharkdata/validate_core.go` (`<= 400` LOC): `IssueLevel`, `ValidationIssue`, `ValidationReport`, `Validate`/`ValidateAt`, directory orchestration.
     - `internal/sharkdata/validate_workflow.go` (`<= 400` LOC): exported `EntityWorkflowFile` struct and `EntityWorkflowFiles() []EntityWorkflowFile` returning a fresh slice of all 8 canonical `(Slot, Filename)` pairs (`epic`, `feature`, `task`, `bug`, `change`, `tech_debt`/`tech-debt.yaml`, `question`/`question.yaml`, `sprint`/`sprint.yaml`), `expectedWorkflowFiles` derived from it (now enforcing `question.yaml`), `validateWorkflowYAML` (decomposed), `extractWorkflowRefs` (decomposed), `validateWorkflowAgentRefs`.
     - `internal/sharkdata/validate_templates.go` (`<= 400` LOC): exported `IncludeDirectivePattern` (`regexp.MustCompile(...)`), prompt/skill/agent include checks (`validatePromptIncludes` decomposed), frontmatter validation (`validateSkillFrontmatter` decomposed), `validateLegacyInstructionLiterals`, `sharkAttackRosterPath`, `validateRosterMember`/`validateRosterFields` (decomposed).
     - `internal/sharkdata/validate_refs.go` (`<= 400` LOC): `validateCrossEntityPromptPrefix` (decomposed), `validateHostLocalPaths` (decomposed), `validateUnreferencedPrompts` (decomposed), override/manifest checks.
  2. Preserve all unexported test-used symbols (`embeddedFS`, `embedRootDir`, `walkEmbedded`, `sharkAttackRosterPath`) so `embed_test.go`, `overrides_status_test.go`, `override_baseline_test.go`, and `shark_attack_test.go` pass untouched.
  3. Deduplicate validator constants across consumers (cycle-free; `internal/sharkdata` imports `0` `internal/*` packages):
     - `internal/templates/includes.go`: replace local `includeDirectivePattern` with `sharkdata.IncludeDirectivePattern`; decompose `resolveDepth` (`gocyclo=12`) and `resolveContent` (`gocyclo=13`) to `<= 10`.
     - `internal/templates/orchestrator_renderer.go` (`537` LOC > `500`): split out `internal/templates/orchestrator_funcs.go` (`<= 150` LOC: `orchestratorFuncs`, `stripFrontmatter`, `splitLines`), keeping `orchestrator_renderer.go <= 420` LOC; replace `defaultSharkDataDirName` with `sharkdata.SharkDataDirName`; decompose `NewOrchestratorRenderer` and `newOrchestratorRendererFromEmbed`.
     - `internal/templates/file_templates.go`: replace `defaultSharkDataDirName` references (`:22,:81`) with `sharkdata.SharkDataDirName`.
     - `internal/config/workflow/yaml_loader.go`: derive `yamlEntityFiles` from `sharkdata.EntityWorkflowFiles()`; decompose `LoadMultiLevelWorkflowFromYAMLDir` (extract `loadSingleEntityWorkflowYAML`).
  4. Update `internal/sharkdata/overrides_status.go`: fix stale `embed.go` comment on line 66 **and** decompose `classifyOverride` (`:229`, `funlen=54` -> `<= 50`) and `OverrideStatusAt` (`:116`, `gocyclo=15` -> `<= 10`) so `--whole-files` lint passes while frozen `overrides_status_test.go` remains green.
  5. Update `internal/cli/commands/sharkdata_cmd.go`: fix stale `embed.go` comment on line 5 **and** update `runSharkValidate` (`shark admin validate-data`, `:371`) so that when `report.HasErrors()` is true, **both** text mode and `--json` mode return a typed `*cli.ExitError` with exit code `1` (while `--json` mode still emits exactly one JSON object on stdout before returning the exit error). Add `internal/cli/commands/sharkdata_validate_test.go` testing both modes.
  6. Add `internal/sharkdata/validate_workflow_test.go` verifying all 8 canonical workflow files are returned by `EntityWorkflowFiles()` (including `question.yaml`), `ValidateAt` passes on the default bundle, and removing `question.yaml` produces an `IssueLevelError` with `Path == "workflow/question.yaml"` (do **not** assert `len(report.Issues) == 1`, because missing `question.yaml` also triggers `canonicalQuestionStepLiterals` skill warnings).

- **REQ-F-002 (Zero-Domain-Import Shared Leaf Package `internal/envelopeguards` — `CONTRACT-F04-002`):**
  1. Create `internal/envelopeguards/guards.go` (0 `internal/*` imports, `<= 250` LOC, **zero production identifiers or struct names containing `Sweep` or `Defect`** to satisfy `TestDefectClassSweepNoGoPersistenceIntroduced`):
     - Exported constants: `SummaryMaxBytes = 1000`, `PointerMaxBytes = 2048`, `IdentityMaxBytes = 256`, `MaxCollectionItems = 100`, `MaxPayloadBytes = 256 * 1024`.
     - Exported patterns/lists: `CredentialLabelPatterns()` (returning regexes matching `(?i)password\s*=`, `(?i)authorization\s*:`, `(?i)bearer(?:\s|:)`), `ForbiddenSubstrings()` (`api_key`, `system prompt`, `user prompt`, `assistant:`).
     - Exported `BoundedTextViolation` enum and `CheckBoundedText(value string, minBytes, maxBytes int) BoundedTextViolation` enforcing the **exact existing 4-check order** used across all three packages today:
       1. `BoundedTextNotTrimmed` — `strings.TrimSpace(value) != value`
       2. `BoundedTextInvalidUTF8` — `!utf8.ValidString(value)`
       3. `BoundedTextOutOfBounds` — `len(value) < minBytes || len(value) > maxBytes`
       4. `BoundedTextForbidden` — `ContainsForbiddenContent(value)` (credential regexes, then lowercase forbidden substrings)
       Returns `BoundedTextOK` when all checks pass.
     - Exported helpers: `ContainsForbiddenContent(value string) bool` and `FindDuplicateJSONKey(data []byte) (string, bool)` (byte-for-byte duplicate-key walker using `encoding/json.Decoder`).
  2. Create `internal/envelopeguards/guards_test.go` covering every bound, redaction pattern, forbidden substring, every `BoundedTextViolation` value and precedence order (`not trimmed` before `invalid UTF-8` before `out of bounds` before `forbidden`), and nested/escaped/array duplicate JSON keys.
  3. Migrate all 3 consumers while preserving existing package-local `const` aliases (`= envelopeguards.*`) and **exact existing error types and message strings** (including `"must be trimmed"` and `"must be valid UTF-8"`, plus `e38_f09_interactions_test.go:1205,1255`):
     - `internal/models/question.go`: alias shared bounds, delegate `ValidateQuestionBoundedText` to `envelopeguards.CheckBoundedText(value, minBytes, maxBytes)` (keeping `Responders` `1..10`), decompose `(QuestionState).Validate` (`gocyclo=22` -> `<= 10`). Add new `internal/models/question_bounded_text_test.go` (`question_test.go` is frozen) asserting exact untrimmed and invalid-UTF-8 error messages.
     - `internal/gateresult/gateresult.go` and `internal/gateresult/text.go`: alias shared bounds, delegate `boundedText` and duplicate-JSON-key checks to `envelopeguards`. Add `internal/gateresult/text_test.go` asserting exact untrimmed and invalid-UTF-8 messages. Leave `gateresult/role.go` and `role_test.go` untouched.
     - `internal/workercontrol/envelope.go`: alias shared bounds (keeping `OpaqueJSONMaxBytes = 4096` local), delegate `boundedText` and duplicate-JSON-key checks to `envelopeguards`, decompose `(EvidenceRef).validate` (`gocyclo=12` -> `<= 10`). Add `internal/workercontrol/envelope_bounded_text_test.go` asserting exact untrimmed and invalid-UTF-8 messages. Leave `workercontrol/question.go` untouched.

- **REQ-F-003 (Widened `DispatchPreflighter.Preflight(DispatchInput)` & `outcome_routing.go` Deprecation Boundary — `CONTRACT-F04-003`):**
  1. Widen `runner.DispatchPreflighter` (`internal/runner/dispatcher.go:69-71`) to:
     ```go
     type DispatchPreflighter interface {
         Preflight(input DispatchInput) error
     }
     ```
  2. Implement `Preflight(input DispatchInput) error` identically in `ClaudeDispatcher` (`internal/runner/claude_dispatcher.go`) and `CodexDispatcher` (`internal/runner/codex_dispatcher.go`) via a shared helper in `internal/runner/dispatcher.go` (avoiding duplication):
     - (a) Check local binary availability via `lookPath` (`claude` / `codex`).
     - (b) Explicitly reject raw NUL bytes (`strings.IndexByte(input.Model, 0) >= 0 || strings.IndexByte(input.Effort, 0) >= 0`) **before** enum or `BuildCommand` checks (prevents `codex_dispatcher.go`'s `%q` from masking `\x00`).
     - (c) Normalize `effort := strings.ToLower(strings.TrimSpace(input.Effort))`; if `effort != ""`, verify membership in `action.ValidEffortLevels` (`low`, `medium`, `high`, `xhigh` from `internal/config/action`).
     - (d) Verify `d.BuildCommand(DispatchInput{Model: input.Model, Effort: input.Effort})` succeeds without error.
     - Update the `Preflight` calls inside `Dispatch` (`claude_dispatcher.go:77`, `codex_dispatcher.go:79`) to pass `DispatchInput{Model: input.Model, Effort: input.Effort}`.
  3. Update `internal/cli/commands/run_leases.go:167` to call `preflighter.Preflight(runner.DispatchInput{Model: action.Model, Effort: action.Effort})`, preserving `routeDiagnosticText` credential redaction and `X-08` `--json` stdout purity (redact any diagnostic effort value via `routeDiagnosticValue` if included in the formatted error).
  4. Update test doubles & unit tests: `internal/cli/commands/b108_lease_execution_test.go:106`, `internal/runner/dispatcher_preflight_test.go` (add valid efforts `""`/`low`/`medium`/`high`/`xhigh`, uppercase/whitespace normalization, invalid effort, NUL byte in `Model`, NUL byte in `Effort`), and new `internal/cli/commands/run_leases_preflight_test.go` verifying pre-claim rejection and `routeDiagnosticText` credential redaction for credential-bearing invalid `Effort`.
  5. Add formal boundary doc comments to `internal/runner/outcome_routing.go` and `internal/runner/controller_question.go:77-86`:
     - Explicitly mark non-`gate_result_v1` line-scanned outcome parsing (`RECOMMENDED OUTCOME:` and trailing JSON outcome objects) as **deprecated for new workflows** while retained for shipped workflow `spawn_agent` steps still on the legacy result contract (17 of 32 steps) as well as existing `internal/runner/` and `tests/contracts/` test suites.
     - Explicitly note that `guardedTransitionOptions` (`outcome_routing.go:63-78`) is **active** lease-guard infrastructure with **3 production callers**: `controller_advance.go:48`, `controller_cascade.go:230`, and `controller_spawn_result.go:302` (not deprecated).
     - Describe `QUESTION_RESPONSE_JSON:` in `controller_question.go` as the active Question-entity worker handoff contract (routed via `controller_spawn.go:75` before generic `result_contract` dispatch, distinct from `gate_result_v1`), not to be adopted by non-Question workflows.
     - Zero behavioral changes to `outcome_routing.go` or `controller_question.go`.
  6. Keep `B127` (`internal/runner/codex_dispatcher_test.go`) and `B128` (`internal/config/workflow/b128_feature_rework_test.go`) untouched and passing.

- **REQ-F-004 (`I-02` / `I-04` Cross-Feature Consumer Tests, `X-07`/`X-08`/`X-11`/`X-12`/`X-13` Validation & Full Gate Verification):**
  Add `tests/contracts/e44_f04_interactions_test.go` covering:
  - **`I-02` (`E44-F01` → `E44-F04`):** `shark admin validate-data` (both text and `--json` modes) failing with typed exit code `1` and reporting an error on `workflow/question.yaml` when `question.yaml` is missing from a temp `shark-data/workflow/` dir (single JSON object on stdout in `--json` mode), and `run_leases.go` pre-claim preflight rejecting a credential-bearing invalid `Effort` before claim acquisition with redacted diagnostics and pure `--json` stdout (`X-08`).
  - **`I-04` (`E44-F03` → `E44-F04`):** consumer round-trip verifying `PlanHierarchyService.DescribeDispatchableChildren` seam and `envelopeguards` bounds / duplicate-key / forbidden-content enforcement alongside `gatepersist` / widened key types (`TD-###`, `I-YYYY-MM-DD-##`).

### File Modification, Creation & Deletion Inventory

- **Delete:** `internal/sharkdata/embed.go`
- **Create:**
  - `internal/sharkdata/embed_fs.go`
  - `internal/sharkdata/validate_core.go`
  - `internal/sharkdata/validate_workflow.go`
  - `internal/sharkdata/validate_templates.go`
  - `internal/sharkdata/validate_refs.go`
  - `internal/sharkdata/validate_workflow_test.go`
  - `internal/templates/orchestrator_funcs.go`
  - `internal/cli/commands/sharkdata_validate_test.go`
  - `internal/envelopeguards/guards.go`
  - `internal/envelopeguards/guards_test.go`
  - `internal/models/question_bounded_text_test.go`
  - `internal/gateresult/text_test.go`
  - `internal/workercontrol/envelope_bounded_text_test.go`
  - `internal/cli/commands/run_leases_preflight_test.go`
  - `tests/contracts/e44_f04_interactions_test.go`
- **Modify:**
  - `internal/sharkdata/overrides_status.go` (comment + decompose `classifyOverride` & `OverrideStatusAt`)
  - `internal/cli/commands/sharkdata_cmd.go` (comment + typed exit code `1` in text & `--json` modes of `runSharkValidate`)
  - `internal/templates/includes.go`
  - `internal/templates/orchestrator_renderer.go`
  - `internal/templates/file_templates.go`
  - `internal/config/workflow/yaml_loader.go`
  - `internal/models/question.go`
  - `internal/gateresult/gateresult.go`
  - `internal/gateresult/text.go`
  - `internal/workercontrol/envelope.go`
  - `internal/runner/dispatcher.go`
  - `internal/runner/claude_dispatcher.go`
  - `internal/runner/codex_dispatcher.go`
  - `internal/runner/outcome_routing.go` (doc comments only)
  - `internal/runner/controller_question.go` (doc comments only)
  - `internal/cli/commands/run_leases.go`
  - `internal/cli/commands/b108_lease_execution_test.go`
  - `internal/runner/dispatcher_preflight_test.go`

### Non-Functional Requirements

- **NFR-001 (Code limits & lint):** All 5 `internal/sharkdata/` split files are `<= 400` LOC; all other new/split/edited Go files are `<= 450` LOC (`<= 500` hard cap); `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4` (`--whole-files`); `0` new `//nolint` directives.
- **NFR-002 (Frozen files — `0` lines diff vs `c31508dc`):**
  1. `internal/sharkdata/embed_test.go`
  2. `internal/sharkdata/overrides_status_test.go`
  3. `internal/sharkdata/override_baseline_test.go`
  4. `internal/models/question_test.go`
  5. `internal/gateresult/role.go`
  6. `internal/gateresult/role_test.go`
  7. `internal/workercontrol/question.go`
  8. `internal/templates/b036_prompt_crawl_test.go`
  9. `internal/templates/orchestrator_renderer_test.go`
  10. `internal/templates/task_execution_templates_test.go`
  11. `internal/config/workflow/yaml_loader_test.go`
  12. `internal/runner/codex_dispatcher_test.go` (`B127`)
  13. `internal/config/workflow/b128_feature_rework_test.go` (`B128`)
- **NFR-003 (Zero `Sweep`/`Defect` identifiers in `internal/envelopeguards`):** `TestDefectClassSweepNoGoPersistenceIntroduced` passes untouched without allowlist additions.
- **NFR-004 (Test isolation & preserved benchmark contracts):** All unit tests pass with unreachable Turso URL; `make test`, `make test-sqld` (`0` skips), and `make test-bench` (`X-06`–`X-14`) pass green.

### Acceptance Criteria

- **AC-01 (`REQ-F-001`):** `internal/sharkdata/embed.go` deleted; 5 cohesive files each `<= 400` LOC with `0` `internal/*` imports; `EntityWorkflowFiles()` includes all 8 workflow YAMLs (`question.yaml` included) and removing `question.yaml` yields an `IssueLevelError` on `"workflow/question.yaml"`; `overrides_status.go` decomposed cleanly; `shark admin validate-data` returns typed exit code `1` in both text and `--json` modes on errors (single JSON object on stdout); `includes.go`, `orchestrator_renderer.go` (`<= 420` LOC) + `orchestrator_funcs.go`, `file_templates.go`, and `yaml_loader.go` reuse `sharkdata` constants/slice with `0` lint findings.
- **AC-02 (`REQ-F-002`):** `internal/envelopeguards` has `0` `internal/*` imports and `0` `Sweep`/`Defect` identifiers; `CheckBoundedText(value, minBytes, maxBytes)` preserves the exact 4-check order (`trimmed`, `valid UTF-8`, `[minBytes, maxBytes]`, `forbidden content`); `models/question.go`, `gateresult/{gateresult,text}.go`, and `workercontrol/envelope.go` delegate to `envelopeguards` while preserving exact package error messages (including untrimmed and invalid-UTF-8 messages verified by dedicated tests) and `e38_f09_interactions_test.go`.
- **AC-03 (`REQ-F-003`):** `DispatchPreflighter.Preflight(DispatchInput)` rejects invalid effort and raw NUL bytes in `Model`/`Effort` on both dispatchers and pre-claim in `run_leases.go` while redacting credentials; `outcome_routing.go` carries formal deprecation comments noting legacy shipped callers and all 3 active callers of `guardedTransitionOptions`, and `controller_question.go` documents `QUESTION_RESPONSE_JSON:` as the active Question-entity handoff contract (not for non-Question workflows); `B127`/`B128` tests pass untouched.
- **AC-04 (`REQ-F-004`):** `tests/contracts/e44_f04_interactions_test.go` passes; `make fmt && make lint && make lint-sqld && make lint-bench`, `make check-file-length BASELINE=3302001535d17587aa2e61d979e717f7fdfca4e2`, `0` diffs on all 13 `NFR-002` files, `make test`, `make test-sqld` (`0` skips), and `make test-bench` (`X-06`–`X-14`) all pass.

### Out of Scope

- Viewer SPA modularization and strict CSP (`E45`).
- Database schema changes or migrations (remains Schema `v37`).
- Removing legacy `outcome_routing.go` text parsing (retained behind formal deprecation boundary for existing runner/contract test suites).

## Cross-feature interactions

- **Consumes**: `I-02` (`live`) — typed CLI exit-code propagation and `atomic.Pointer[T]` container lifecycle from `E44-F01` consumed by `shark admin validate-data` and `run_leases.go` pre-claim preflight; shape source: `architecture.md#31-cli-typed-exit-code-atomic-singletons-and-unified-serverviewer-config-wiring`; producer contract test: `tests/contracts/e44_interactions_test.go#TestTC_I02_ValidateAndPreflightExitPropagation`; additional F04 consumer test: `tests/contracts/e44_f04_interactions_test.go#TestTC_I02_SharkValidateDataAndRunPreflight`.
- **Consumes**: `I-04` (`live`) — widened `KeyService.Parse`/`DetectEntityType` (digit-leading slugs, `commands.DetectEntityType` delegation, `gatepersist.kickbackEntityType` rejecting `EntityTypeIdea`) and `PlanHierarchyService.DescribeDispatchableChildren` from `E44-F03`; shape source: `architecture.md#33-consolidated-aggregate-transitions-set-oriented-cascade-hierarchy-and-workflow-status-queries`; producer contract test: `tests/contracts/e44_interactions_test.go#TestTC_I04_WidenedKeysGatepersistAndPlanHierarchyCascade`; additional F04 consumer test: `tests/contracts/e44_f04_interactions_test.go#TestTC_I04_ConsumerRoundTrip`.

## Cross-epic integrations

- **Validates**: `X-07` (preserved `make test-bench`) — Shark-bench run driver & metric collection; producer: `E22-F08`; consumer: `E40-F02`; shape source: `E40 architecture "Run lifecycle and isolation contract" and "Metric collection and artifact schema"; E22-F08 RunController surface`; CX note: `A v1 batch fails with the changed field named instead of publishing corrupt metrics`; verification: `make test-bench` (`E40 UAT-01, UAT-07, and the X-07 canary`).
- **Validates**: `X-08` (preserved `make test-bench`) — `shark run` stderr liveness & JSON stdout purity; producer: `E40-F04`; consumer: `E22` (all stdout callers); shape source: `E40 architecture "Run liveness contract"; internal/cli/commands/run.go progress callback and ticker`; CX note: `Every shark run user gains liveness while stdout remains one RunResult`; verification: `make test-bench` (`E40 UAT-06 and X-08`) + `tests/contracts/e44_f04_interactions_test.go#TestTC_I02_SharkValidateDataAndRunPreflight`.
- **Validates**: `X-11` (preserved `make test-bench`) — Canonical host-side keyed lifecycle loop; producer: `E38-F07`, `E38-F09`; consumer: `E40-F08`; shape source: `E38-F07 and E38-F09 feature contracts; Shark Rider run procedure; E40 architecture "Lifecycle v2 controller boundary"`; CX note: `The benchmark records and schedules the loop but does not create a second workflow engine, claim store, or prompt assembler`; verification: `make test-bench` (`E40 UAT-11 and UAT-12`).
- **Validates**: `X-12` (preserved `make test-bench`) — Installed `shark-data` content bundle identity digest; producer: `E32-F04`; consumer: `E40-F09`; shape source: `E32-F04 Shark-data canonical-content contract; E40 architecture "Lifecycle evaluation record contract"`; CX note: `Operators see a comparison rejected with the differing content digest rather than a misleading quality delta`; verification: `make test-bench` (`E40 UAT-14`).
- **Validates**: `X-13` (preserved `make test-bench`) — Durable Question lifecycle during scored runs; producer: `E39-F04`; consumer: `E40-F08`; shape source: `E39 architecture and E39-F04 consumer handoff; E40 architecture "Lifecycle run record contract"`; CX note: `Missing authorized input remains a visible unresolved_gate; the benchmark never invents a decision or hides the blocking Question in transcript-only state`; verification: `make test-bench` (`E40 UAT-12`).
