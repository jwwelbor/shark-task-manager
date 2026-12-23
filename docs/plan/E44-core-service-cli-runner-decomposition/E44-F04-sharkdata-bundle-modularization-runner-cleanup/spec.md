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

- **REQ-F-001 (`internal/sharkdata/` 5-File Split, `question.yaml` Validation & Constant Deduplication — `CONTRACT-F04-001`):**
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
  4. Update stale `"embed.go"` comments in `internal/cli/commands/sharkdata_cmd.go:5` and `internal/sharkdata/overrides_status.go:66`.
  5. Add `internal/sharkdata/validate_workflow_test.go` verifying all 8 canonical workflow files are returned by `EntityWorkflowFiles()` (including `question.yaml`), `ValidateAt` passes on the default bundle, and removing `question.yaml` produces an `IssueLevelError` with `Path == "workflow/question.yaml"` (do **not** assert `len(report.Issues) == 1`, because missing `question.yaml` also triggers `canonicalQuestionStepLiterals` skill warnings).

- **REQ-F-002 (Zero-Domain-Import Shared Leaf Package `internal/envelopeguards` — `CONTRACT-F04-002`):**
  1. Create `internal/envelopeguards/guards.go` (0 `internal/*` imports, `<= 250` LOC, **zero production identifiers or struct names containing `Sweep` or `Defect`** to satisfy `TestDefectClassSweepNoGoPersistenceIntroduced`):
     - Exported constants: `SummaryMaxBytes = 1000`, `PointerMaxBytes = 2048`, `IdentityMaxBytes = 256`, `MaxCollectionItems = 100`, `MaxPayloadBytes = 256 * 1024`.
     - Exported patterns/lists: `CredentialLabelPatterns()` (fresh slice or unexported compiled slice exposed via helper matching `(?i)password\s*=`, `(?i)authorization\s*:`, `(?i)bearer(?:\s|:)`), `ForbiddenSubstrings()` (`api_key`, `system prompt`, `user prompt`, `assistant:`).
     - Exported helpers: `BoundedTextViolation` enum (`BoundedTextOK`, `BoundedTextEmpty`, `BoundedTextTooLong`, `BoundedTextForbidden`, `BoundedTextCredential`), `CheckBoundedText(value string, maxBytes int) BoundedTextViolation` (exact 4-check order, **no** control-char check), `ContainsForbiddenContent(value string) (reason string, forbidden bool)` (optional convenience matching existing callers), and `FindDuplicateJSONKey(data []byte) (string, bool)` (byte-for-byte duplicate-key walker using `encoding/json.Decoder`).
  2. Create `internal/envelopeguards/guards_test.go` covering every bound, redaction pattern, forbidden substring, 4-check ordering precedence, and nested/escaped/array duplicate JSON keys.
  3. Migrate all 3 consumers while preserving existing package-local `const` aliases (`= envelopeguards.*`) and **exact existing error types and message strings** (preserving `e38_f09_interactions_test.go:1211,1233`):
     - `internal/models/question.go`: alias shared bounds, delegate bounded-text checks to `envelopeguards.CheckBoundedText` (keeping `Responders` `1..10`), decompose `(QuestionState).Validate` (`gocyclo=22` -> `<= 10`).
     - `internal/gateresult/gateresult.go` and `internal/gateresult/text.go`: alias shared bounds, delegate bounded-text & duplicate-JSON-key checks to `envelopeguards`. Leave `gateresult/role.go` and `role_test.go` untouched.
     - `internal/workercontrol/envelope.go`: alias shared bounds (keeping `OpaqueJSONMaxBytes = 4096` local), delegate bounded-text & duplicate-JSON-key checks to `envelopeguards`, decompose `(EvidenceRef).validate` (`gocyclo=12` -> `<= 10`). Leave `workercontrol/question.go` untouched.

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
     - Update `BuildCommand` internal call sites (`claude_dispatcher.go:77`, `codex_dispatcher.go:79`) to pass `DispatchInput{Model: input.Model, Effort: input.Effort}` (or full `input` without mutating instruction checks — validate `Model`/`Effort` cleanly).
  3. Update `internal/cli/commands/run_leases.go:167` to call `preflighter.Preflight(runner.DispatchInput{Model: action.Model, Effort: action.Effort})`, preserving `routeDiagnosticText` credential redaction and `X-08` `--json` stdout purity (redact any diagnostic effort value via `routeDiagnosticValue` if included in the formatted error).
  4. Update test doubles & unit tests: `internal/cli/commands/b108_lease_execution_test.go:106`, `internal/runner/dispatcher_preflight_test.go` (add valid efforts `""`/`low`/`medium`/`high`/`xhigh`, uppercase/whitespace normalization, invalid effort, NUL byte in `Model`, NUL byte in `Effort`), and new `internal/cli/commands/run_leases_preflight_test.go` verifying pre-claim rejection and `routeDiagnosticText` credential redaction for credential-bearing invalid `Effort`.
  5. Add formal deprecation boundary doc comments to `internal/runner/outcome_routing.go` and `internal/runner/controller_question.go:82-106`:
     - Explicitly mark non-`gate_result_v1` line-scanned outcome parsing (`RECOMMENDED OUTCOME:`, `QUESTION_RESPONSE_JSON:`) as **deprecated for new workflows** while preserved for existing runner and contract test suites (citing `internal/runner/` and `tests/contracts/` test coverage).
     - Explicitly note that `guardedTransitionOptions` (`outcome_routing.go:63-78`) is **active** lease-guard infrastructure called by `controller_advance.go:48` and `controller_cascade.go:230` (not deprecated).
     - Zero behavioral changes to `outcome_routing.go` or `controller_question.go`.
  6. Keep `B127` (`internal/runner/codex_dispatcher_test.go`) and `B128` (`internal/config/workflow/b128_feature_rework_test.go`) untouched and passing.

- **REQ-F-004 (`I-02` / `I-04` Cross-Feature Contract Verification & `make test-bench` Non-Regression):**
  Add `tests/contracts/e44_f04_interactions_test.go` covering:
  - **`I-02` (`E44-F01` → `E44-F04`):** `shark validate` failing with non-zero typed exit when `question.yaml` is missing from a temp `shark-data/workflow/` dir, and `run_leases.go` pre-claim preflight rejecting a credential-bearing invalid `Effort` before claim acquisition with redacted diagnostics and pure `--json` stdout (`X-08`).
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
  - `internal/envelopeguards/guards.go`
  - `internal/envelopeguards/guards_test.go`
  - `internal/cli/commands/run_leases_preflight_test.go`
  - `tests/contracts/e44_f04_interactions_test.go`
- **Modify:**
  - `internal/templates/includes.go`
  - `internal/templates/orchestrator_renderer.go`
  - `internal/templates/file_templates.go`
  - `internal/config/workflow/yaml_loader.go`
  - `internal/cli/commands/sharkdata_cmd.go` (comment only)
  - `internal/sharkdata/overrides_status.go` (comment only)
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
- **NFR-004 (Test isolation & preserved benchmark contracts):** All unit tests pass with unreachable Turso URL; `make test-sqld` (`0` skips) and `make test-bench` (`X-06`–`X-14`) pass green.

### Acceptance Criteria

- **AC-01 (`REQ-F-001`):** `internal/sharkdata/embed.go` deleted; 5 cohesive files each `<= 400` LOC with `0` `internal/*` imports; `EntityWorkflowFiles()` includes all 8 workflow YAMLs (`question.yaml` included) and removing `question.yaml` yields an `IssueLevelError` on `"workflow/question.yaml"`; `includes.go`, `orchestrator_renderer.go` (`<= 420` LOC) + `orchestrator_funcs.go`, `file_templates.go`, and `yaml_loader.go` reuse `sharkdata` constants/slice with `0` lint findings.
- **AC-02 (`REQ-F-002`):** `internal/envelopeguards` has `0` `internal/*` imports and `0` `Sweep`/`Defect` identifiers; `models/question.go`, `gateresult/{gateresult,text}.go`, and `workercontrol/envelope.go` delegate to `envelopeguards` while preserving exact package error messages and `e38_f09_interactions_test.go`.
- **AC-03 (`REQ-F-003`):** `DispatchPreflighter.Preflight(DispatchInput)` rejects invalid effort and raw NUL bytes in `Model`/`Effort` on both dispatchers and pre-claim in `run_leases.go` while redacting credentials; `outcome_routing.go` and `controller_question.go:82-106` carry formal deprecation comments noting active `guardedTransitionOptions`; `B127`/`B128` tests pass untouched.
- **AC-04 (`REQ-F-004`):** `tests/contracts/e44_f04_interactions_test.go` passes; `make fmt && make lint && make lint-sqld && make lint-bench`, `make check-file-length BASELINE=3302001535d17587aa2e61d979e717f7fdfca4e2`, `0` diffs on all 13 `NFR-002` files, `make test-sqld` (`0` skips), and `make test-bench` (`X-06`–`X-14`) all pass.
