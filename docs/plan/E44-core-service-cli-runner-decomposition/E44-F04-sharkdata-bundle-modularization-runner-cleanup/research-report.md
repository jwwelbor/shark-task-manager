---
research_schema: 2
rigor: complex
categories:
  - backend
  - api
  - data
  - workflow_operations
related_work: true
---

# E44-F04 Research Report: sharkdata Bundle Modularization & Runner Cleanup

## Scope

Survey `internal/sharkdata/embed.go` (1,553 LOC) and its constant-deduplication consumers (`internal/templates/{includes,orchestrator_renderer,file_templates}.go`, `internal/config/workflow/yaml_loader.go`), duplicated envelope bounds/redaction/duplicate-JSON-key logic across `internal/models/question.go`, `internal/gateresult/{gateresult,text}.go`, and `internal/workercontrol/envelope.go`, `runner.DispatchPreflighter` (`note 8584`), and the `internal/runner/outcome_routing.go` + `controller_question.go` deprecation boundary plus `B127`/`B128` guards at commit `c31508dc`. Primary scope: [feature.md](feature.md), [epic.md](../epic.md), and [architecture.md](../architecture.md) §3.4.

**Live counterpart statuses verified in Shark:** `E43=completed`, `E44-F01=completed`, `E44-F02=completed`, `E44-F03=completed`, `E44-F04=draft`.

**Shared vocabulary:**
- **`EntityWorkflowFile` / `EntityWorkflowFiles()`:** Canonical 8-entry `(Slot, Filename)` list exported from `internal/sharkdata` (zero `internal/*` imports), including `question.yaml`, shared with `internal/config/workflow/yaml_loader.go`.
- **`IncludeDirectivePattern`:** Exported compiled regex in `internal/sharkdata` matching `{{include: ...}}` and `{{augment: ...}}`, reused by `internal/templates/includes.go`.
- **`internal/envelopeguards`:** Zero-domain-import leaf package centralizing shared byte bounds, collection limits, credential/forbidden-substring patterns, bounded-text checks, and duplicate-JSON-key scanning. **Naming guard:** no production identifier may contain `Sweep` or `Defect` (per `TestDefectClassSweepNoGoPersistenceIntroduced`).
- **`DispatchPreflighter.Preflight(DispatchInput)`:** Widened pre-claim dispatch validation checking executable availability, `action.ValidEffortLevels`, explicit NUL-byte safety on `Model`/`Effort`, and `BuildCommand(DispatchInput{Model, Effort})`.

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E44-core-service-cli-runner-decomposition/E44-F04-sharkdata-bundle-modularization-runner-cleanup/feature.md; docs/plan/E44-core-service-cli-runner-decomposition/epic.md; docs/plan/E44-core-service-cli-runner-decomposition/architecture.md
- [x] `affected_implementation_or_contract` — Evidence: internal/sharkdata/embed.go; internal/templates/includes.go; internal/templates/orchestrator_renderer.go; internal/templates/file_templates.go; internal/config/workflow/yaml_loader.go; internal/models/question.go; internal/gateresult/{gateresult,text}.go; internal/workercontrol/envelope.go; internal/runner/{dispatcher,claude_dispatcher,codex_dispatcher,outcome_routing,controller_question}.go; internal/cli/commands/run_leases.go
- [x] `related_work` — Evidence: internal/sharkdata/embed_test.go; internal/sharkdata/overrides_status_test.go; internal/sharkdata/override_baseline_test.go; internal/runner/codex_dispatcher_test.go; internal/config/workflow/b128_feature_rework_test.go; internal/config/action/orchestrator.go:67-74
- [x] `pattern_contract` — Evidence: internal/sharkdata/embed.go:53-56,394-422; internal/config/workflow/yaml_loader.go:18-33; internal/runner/dispatcher.go:66-71; internal/cli/commands/run_leases.go:159-185
- [x] `dependency_impact` — Evidence: grep for `DispatchPreflighter`/`Preflight(` across `internal/runner/` and `internal/cli/commands/` (8 exact sites); grep for `embed.go` comments (`sharkdata_cmd.go:5`, `overrides_status.go:66`); grep for `expectedWorkflowFiles`, `includeDirectivePattern`, `defaultSharkDataDirName`
- [x] `cross_boundary_risks` — Evidence: internal/sharkdata/embed_test.go:829-895 (`TestDefectClassSweepNoGoPersistenceIntroduced`); `codex_dispatcher.go` `%q` escaping of `\x00`; `question.yaml` removal cascading into `canonicalQuestionStepLiterals` skill warnings; `guardedTransitionOptions` active callers (`controller_advance.go:48`, `controller_cascade.go:230`)
- [x] `alternatives` — Evidence: cycle-free export direction (`internal/sharkdata` stays at 0 `internal/*` imports); `const` alias preservation in `models`/`gateresult`/`workercontrol` instead of breaking external callers; preserving legacy `outcome_routing.go` behind deprecation boundary instead of deleting 44+ test files

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| `internal/sharkdata/embed.go` (`1,553` LOC) | SPLIT | Delete `embed.go` and split into 5 cohesive `<= 400`-LOC files (`embed_fs.go`, `validate_core.go`, `validate_workflow.go`, `validate_templates.go`, `validate_refs.go`), decomposing 10 functions exceeding `funlen <= 50` / `gocyclo <= 10`. Preserve unexported test-used symbols (`embeddedFS`, `embedRootDir`, `walkEmbedded`, `sharkAttackRosterPath`). |
| `expectedWorkflowFiles` missing `"question.yaml"` | EXTEND | All 8 workflow YAMLs exist in `internal/sharkdata/default_data/workflow/` (including `question.yaml`). Export `EntityWorkflowFile` and `EntityWorkflowFiles()` from `validate_workflow.go` so both `sharkdata` and `config/workflow/yaml_loader.go` consume one canonical 8-entry list. |
| Constant dedup consumers (`templates/`, `config/workflow/`) | EXTEND / SPLIT | `includes.go` (`247` LOC) reuses `sharkdata.IncludeDirectivePattern` and decomposes `resolveDepth`/`resolveContent`. `orchestrator_renderer.go` (`537` LOC > `500`, no exception row) splits out `orchestrator_funcs.go` (~130 LOC) and uses `sharkdata.SharkDataDirName` (along with `file_templates.go`). `yaml_loader.go` (`271` LOC) uses `sharkdata.EntityWorkflowFiles()` and decomposes `LoadMultiLevelWorkflowFromYAMLDir`. |
| Shared `internal/envelopeguards` leaf package | NEW | Replace duplicated numeric bounds (`SummaryMaxBytes=1000`, `PointerMaxBytes=2048`, `IdentityMaxBytes=256`, `MaxCollectionItems=100`, `MaxPayloadBytes=256*1024`), `CredentialLabelPatterns`, `ForbiddenSubstrings`, 4-check bounded-text validator, and duplicate-JSON-key walker across `models/question.go`, `gateresult/{gateresult,text}.go`, and `workercontrol/envelope.go`. Keep package-local `const` aliases (`= envelopeguards.*`) and exact package error formatting. |
| `runner.DispatchPreflighter` (`note 8584`) | EXTEND | Widen interface to `Preflight(input DispatchInput) error` across all 8 repo sites. Validate binary lookup, explicit NUL-byte rejection on `Model` and `Effort`, `action.ValidEffortLevels` (`"" \| "low" \| "medium" \| "high" \| "xhigh"`), and `BuildCommand(DispatchInput{Model, Effort})`. Preserve `routeDiagnosticText` credential redaction in `run_leases.go`. |
| `outcome_routing.go` & `controller_question.go` deprecation | DOCUMENT | Retain runtime behavior untouched for legacy text-outcome parsing (`RECOMMENDED OUTCOME:`, `QUESTION_RESPONSE_JSON:`) exercised by `internal/runner/` and `tests/contracts/` test files, while adding formal deprecation boundary comments explicitly noting active `guardedTransitionOptions` lease-guard infrastructure. |
| `B127` / `B128` regression guards | KEEP | `internal/runner/codex_dispatcher_test.go` (`441` LOC) and `internal/config/workflow/b128_feature_rework_test.go` (`41` LOC) stay untouched (`0`-line diff). |

## Findings

### 1. Domain 1: `internal/sharkdata/` Modularization & Constant Deduplication
- **File inventory & size targets:** `internal/sharkdata/embed.go` (`1,553` LOC, `0` `//nolint`, `0` `internal/*` imports) maps into 5 `<= 400`-LOC files: `embed_fs.go` (~285 LOC), `validate_core.go` (~325 LOC), `validate_workflow.go` (~345 LOC), `validate_templates.go` (~320 LOC), and `validate_refs.go` (~348 LOC). Zero tests assert on `"embed.go"` as a filename; only two comments reference it (`internal/cli/commands/sharkdata_cmd.go:5`, `internal/sharkdata/overrides_status.go:66`).
- **Pre-existing `--whole-files` violations in `embed.go`:** 10 functions exceed `funlen <= 50` or `gocyclo <= 10`: `UpgradeAt` (54/16), `validateWorkflowYAML` (58/17), `extractWorkflowRefs` (44/16), `validatePromptIncludes` (62/17), `validateSkillFrontmatter` (62/16), `validateRosterMember` (42/16), `validateRosterFields` (36/12), `validateCrossEntityPromptPrefix` (72/17), `validateHostLocalPaths` (51/14), `validateUnreferencedPrompts` (48/14), plus boundary `validateLegacyInstructionLiterals` (33/10). Each must be decomposed cleanly when split.
- **Missing `question.yaml` pitfall:** All 8 workflow files (`bug.yaml`, `change.yaml`, `epic.yaml`, `feature.yaml`, `question.yaml`, `sprint.yaml`, `task.yaml`, `tech-debt.yaml`) are present in `internal/sharkdata/default_data/workflow/`. Removing `question.yaml` in a negative test also causes `canonicalQuestionStepLiterals` to fail reading it, emitting extra `ready_for_resolution` warnings in 3 skill files — assert presence of an `IssueLevelError` with `Path == "workflow/question.yaml"`, not `len(report.Issues) == 1`.
- **Cycle-free export direction:** `internal/sharkdata` imports zero `internal/*` packages. Exporting `SharkDataDirName` (existing), `IncludeDirectivePattern`, `EntityWorkflowFile`, and `EntityWorkflowFiles()` allows `internal/templates` and `internal/config/workflow` to depend on `internal/sharkdata` without cycles.
- **Pre-existing `--whole-files` violations in consumers:**
  - `internal/templates/includes.go` (`247` LOC): `resolveDepth` (`gocyclo=12`), `resolveContent` (`gocyclo=13`).
  - `internal/templates/orchestrator_renderer.go` (`537` LOC > `500`, no exception row): split out `internal/templates/orchestrator_funcs.go` (~130 LOC) and decompose `NewOrchestratorRenderer` (funlen=51) and `newOrchestratorRendererFromEmbed` (funlen=64, gocyclo=13).
  - `internal/templates/file_templates.go` (`124` LOC): replace `defaultSharkDataDirName` with `sharkdata.SharkDataDirName`.
  - `internal/config/workflow/yaml_loader.go` (`271` LOC): `LoadMultiLevelWorkflowFromYAMLDir` (funlen=72, gocyclo=17) -> extract `loadSingleEntityWorkflowYAML`.

### 2. Domain 2: `internal/envelopeguards`, `DispatchPreflighter`, and `outcome_routing.go`
- **CRITICAL naming guard:** `TestDefectClassSweepNoGoPersistenceIntroduced` (`internal/sharkdata/embed_test.go:829-895`) fails CI if any non-allowlisted production Go file introduces identifiers or struct names containing `Sweep` or `Defect`. Never use either word stem in `internal/envelopeguards/`.
- **Exact shared semantics:** `models/question.go` (`398` LOC), `gateresult/{gateresult,text}.go` (`476`/`57` LOC), and `workercontrol/envelope.go` (`451` LOC) share identical numeric bounds (`SummaryMaxBytes=1000`, `PointerMaxBytes=2048`, `IdentityMaxBytes=256`, `MaxCollectionItems=100`, `MaxPayloadBytes=256*1024`; `Responders` remains `1..10`, `OpaqueJSONMaxBytes=4096` stays in `workercontrol`), identical `CredentialLabelPatterns` (`(?i)password\s*=`, `(?i)authorization\s*:`, `(?i)bearer(?:\s|:)`), identical `ForbiddenSubstrings` (`api_key`, `system prompt`, `user prompt`, `assistant:`), identical 4-check bounded-text ordering (no control-char check), and byte-for-byte duplicate-JSON-key scanning. Export a `BoundedTextViolation` enum + `CheckBoundedText`, `ContainsForbiddenContent`, and `FindDuplicateJSONKey(data []byte) (string, bool)` so each package preserves its exact `*ValidationError` / `fmt.Errorf` messages (preserving `e38_f09_interactions_test.go:1211,1233`).
- **Pre-existing `--whole-files` violations in consumers:** `internal/models/question.go` `(QuestionState).Validate` (`gocyclo=22`); `internal/workercontrol/envelope.go` `(EvidenceRef).validate` (`gocyclo=12`). `gateresult/gateresult.go` and `text.go` are clean; `gateresult/role.go` stays untouched.
- **`DispatchPreflighter` (all 8 sites verified):** `internal/runner/dispatcher.go:69-71`, `internal/runner/claude_dispatcher.go:58-69,77`, `internal/runner/codex_dispatcher.go:60-71,79`, `internal/cli/commands/run_leases.go:163,167`, `internal/cli/commands/b108_lease_execution_test.go:106`, `internal/runner/dispatcher_preflight_test.go:17,23,41,45`. `action.ValidEffortLevels` lives at `internal/config/action/orchestrator.go:67-74` (not re-exported in `config/aliases.go`). `BuildCommand(DispatchInput{Model, Effort})` works with empty `Instruction` on both dispatchers. **Pitfall:** `codex_dispatcher.go` formats with `%q`, escaping raw `\x00` into literal `\x00` ASCII, so check `strings.IndexByte(input.Model/Effort, 0) >= 0` explicitly **before** enum/`BuildCommand` checks on both dispatchers. In `run_leases.go:167-168`, pass `runner.DispatchInput{Model: action.Model, Effort: action.Effort}` and preserve `routeDiagnosticText` credential redaction.
- **`outcome_routing.go` (`209` LOC) & `controller_question.go` (`106` LOC):** Document that `guardedTransitionOptions` (`outcome_routing.go:63-78`) is **active** lease-guard infrastructure (called by `controller_advance.go:48`, `controller_cascade.go:230`), while legacy text-outcome parsing (`RECOMMENDED OUTCOME:`, `QUESTION_RESPONSE_JSON:`) is deprecated-for-new-workflows and retained strictly for existing runner and contract test suites.

## Decisions

1. **Preserve package-local `const` aliases** (`= envelopeguards.*`) in `models`, `gateresult`, and `workercontrol` so external callers and frozen test files (`question_test.go`, `role_test.go`) compile with zero churn.
2. **Export constants/slice from `internal/sharkdata`** rather than introducing a new tiny package, preserving `0` `internal/*` imports in `internal/sharkdata` and zero import cycles.
3. **Explicit NUL-byte pre-check before `ValidEffortLevels`/`BuildCommand`** in both `ClaudeDispatcher.Preflight` and `CodexDispatcher.Preflight` so raw `\x00` in `Model` or `Effort` is always deterministically rejected regardless of `%q` formatting.
4. **Leave all 13 `NFR-002` frozen/oversized files untouched** (`0` lines diff vs `c31508dc`).

## Sources

- `docs/plan/E44-core-service-cli-runner-decomposition/epic.md`
- `docs/plan/E44-core-service-cli-runner-decomposition/architecture.md` (§3.4)
- `docs/plan/E44-core-service-cli-runner-decomposition/E44-F04-sharkdata-bundle-modularization-runner-cleanup/feature.md`
- `internal/sharkdata/embed.go`, `internal/sharkdata/embed_test.go`, `internal/sharkdata/default_data/workflow/`
- `internal/templates/includes.go`, `internal/templates/orchestrator_renderer.go`, `internal/templates/file_templates.go`
- `internal/config/workflow/yaml_loader.go`, `internal/config/action/orchestrator.go`
- `internal/models/question.go`, `internal/gateresult/gateresult.go`, `internal/gateresult/text.go`, `internal/workercontrol/envelope.go`
- `internal/runner/dispatcher.go`, `internal/runner/claude_dispatcher.go`, `internal/runner/codex_dispatcher.go`, `internal/runner/outcome_routing.go`, `internal/runner/controller_question.go`
- `internal/cli/commands/run_leases.go`, `internal/cli/commands/b108_lease_execution_test.go`, `internal/runner/dispatcher_preflight_test.go`
