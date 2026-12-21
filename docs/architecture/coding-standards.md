# Coding Standards

**Project**: Shark Task Manager
**Stack**: Go 1.23.4, SQLite3/libsql, Cobra CLI, Viper config
**Priorities**: Correctness > Maintainability > Security > Performance

This file is the index and core Go coding standard for the codebase. It covers rules that apply to code quality independent of Shark workflow or agent behavior.

Project workflow, agent instructions, service-layer migration rules, and command usage belong in `CLAUDE.md` and `.claude/rules/`, not in coding standards.

## Standards Index

| Pathway | Use When | Standard |
|---------|----------|----------|
| Core Go | Writing any Go code | This file |
| Repositories and database | Writing SQL, scanning rows, managing persistence resources | [Repositories and Database](coding-standards/repositories-database.md) |
| Tests | Writing or changing Go tests | [Testing](coding-standards/testing.md) |
| Security | Handling input, SQL, filesystem paths, or error exposure | [Security](coding-standards/security.md) |

## Quality Limits

Each limit is an inclusive maximum: a value equal to the limit passes.

| Limit | Value | Applies to | Enforcement | Measuring command |
|-------|-------|------------|-------------|-------------------|
| Cyclomatic complexity | 10 | production and test | tool-enforced (`gocyclo`) | `make lint` |
| Function length (lines) | 50 | production and test | tool-enforced (`funlen`, line limit only) | `make lint` |
| File length (lines) | 500 | production and test | review-enforced | none (review) |
| Nesting depth | 4 | production and test | review-enforced | none (review) |

These limits apply to Go source only: code in other languages in this repository, for example `review_workflow.js`, is not measured.

The measuring command is `make lint`. It measures only the tool-enforced limits, using [`.golangci-limits.yml`](../../.golangci-limits.yml).

- **Function length**: the limit applies to the count `funlen` computes: the lines between the `func` line and the closing-brace line, minus one for each comment between them that `funlen` ties to the function. Blank lines and the later lines of a multi-line signature count. `funlen` subtracts comments, not comment-only lines. A code line with a trailing comment is normally not counted. A `//` comment on its own line is usually not counted either, but a `//` comment that follows a blank line at the end of a body can still count. A comment removes at most one line, however many lines it spans.
- **Baseline**: `make lint` measures every function in each Go file changed since the pinned revision (`new-from-rev`), including functions the change did not touch (`--whole-files`). Unchanged files are not measured.
- **Build-constrained files**: `make lint` measures only the files in the active build. Go files that a platform filename suffix or a `//go:build` constraint leaves out of that build are not measured; their tool-enforced limits are review-enforced.
- **Edited files**: Self-review and code review check file length and nesting depth on every edited file.
- **Nesting depth**: review-enforced because `nestif` scores complexity, not depth.
- **File length**: review-enforced because no configured linter measures it.

### Limit exceptions

| Unit | Limit | Recorded value | Reason | Decision |
|---|---|---|---|---|
| `internal/cli/commands/sprint_test.go` | File length | 3,891 lines | A wholesale split to repair confirmed capture cleanup defects would create a much larger unrelated diff; edits are limited to necessary capture repairs and their prerequisite behavior-preserving limit refactors. | Architect, 2026-12-02, B108 decision note 6157; [revision 8 direction](../plan/bugs/B108.repair-plan-evidence.md#revision-8-review-findings-and-architect-direction). Function length, complexity and nesting remain enforced; growth requires a new decision. |
| `internal/services/feature_service_test.go` | File length | 4,008 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/services/tag_service_test.go` | File length | 2,560 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/runner/controller_test.go` | File length | 2,014 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/services/bug_service_test.go` | File length | 1,940 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e38_f09_interactions_test.go` | File length | 1,473 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/services/entity_service_test.go` | File length | 1,467 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/sharkdata/embed_test.go` | File length | 1,462 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/config/config_test.go` | File length | 1,305 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/config/manager_test.go` | File length | 1,017 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/cli/commands/list_tag_test.go` | File length | 810 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e39_interactions_test.go` | File length | 749 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/cli/commands/next_fanout_test.go` | File length | 734 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/cli/commands/tags_test.go` | File length | 720 lines | Shrunk legacy test suite preserved after TD-279 overengineering cleanup; function length, complexity, and nesting remain enforced, and new tests go in separate <=500-line files. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go` | File length | 2,568 lines | Pre-existing `benchcontracts` oracle suite capped post-TD-279; inline `//nolint` added on pre-existing functions so `benchcontracts` linting stays enforced. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go` | File length | 1,976 lines | Pre-existing `benchcontracts` oracle suite capped post-TD-279; inline `//nolint` added on pre-existing functions so `benchcontracts` linting stays enforced. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i05_stage_evidence_contract_test.go` | File length | 1,663 lines | Pre-existing `benchcontracts` oracle suite capped post-TD-279; inline `//nolint` added on pre-existing functions so `benchcontracts` linting stays enforced. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go` | File length | 1,283 lines | Pre-existing `benchcontracts` oracle suite capped post-TD-279; inline `//nolint` added on pre-existing functions so `benchcontracts` linting stays enforced. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go` | File length | 889 lines | Pre-existing `benchcontracts` oracle suite capped post-TD-279; inline `//nolint` added on pre-existing functions so `benchcontracts` linting stays enforced. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i01_corpus_contract_test.go` | File length | 541 lines | Pre-existing `benchcontracts` oracle suite capped post-TD-279; inline `//nolint` added on pre-existing functions so `benchcontracts` linting stays enforced. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:TestTC078_F10OperatorBaselineContract` | Cyclomatic complexity, Function length | gocyclo 20, funlen 120 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10AssertSchemaShape` | Cyclomatic complexity, Function length | gocyclo 42, funlen 134 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10AssertAggregateSemantics` | Cyclomatic complexity, Function length | gocyclo 14, funlen 52 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10UpstreamVocabViolations` | Cyclomatic complexity | gocyclo 12 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10CheckType` | Cyclomatic complexity | gocyclo 15 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10WalkPointerSegments` | Cyclomatic complexity | gocyclo 12 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10RequiredArrayNonEmptyViolations` | Cyclomatic complexity | gocyclo 11 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10ValidateRetentionManifestRecord` | Cyclomatic complexity | gocyclo 12 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10ValidatePilotAttestationRecord` | Cyclomatic complexity, Nesting depth | gocyclo 18, depth 5 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_f10_operator_baseline_contract_test.go:e40F10AssertInvalidDirectoryCoverage` | Cyclomatic complexity | gocyclo 12 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i01_corpus_contract_test.go:TestTC001_I01CorpusAndOracleContract` | Cyclomatic complexity, Function length | gocyclo 11, funlen 58 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i01_corpus_contract_test.go:e40ValidateItem` | Cyclomatic complexity, Function length | gocyclo 18, funlen 57 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i01_corpus_contract_test.go:TestTC002_I01FixturePackageVisibilityContract` | Cyclomatic complexity | gocyclo 13 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:TestTC001_I02ArtifactContract` | Cyclomatic complexity, Function length | gocyclo 25, funlen 104 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateErrors` | Cyclomatic complexity | gocyclo 17 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateOutcomeConditional` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 28, funlen 65, depth 6 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateManifest` | Cyclomatic complexity, Function length | gocyclo 37, funlen 102 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateStages` | Cyclomatic complexity | gocyclo 14 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateUsage` | Cyclomatic complexity | gocyclo 12 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateRejections` | Cyclomatic complexity | gocyclo 16 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateOracle` | Cyclomatic complexity | gocyclo 13 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i02_artifact_contract_test.go:e40I02ValidateQuality` | Cyclomatic complexity | gocyclo 14 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go:TestTC030_I04ScenarioPackageContract` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 69, funlen 474, depth 6 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go:e40I04CheckPathField` | Cyclomatic complexity | gocyclo 16 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go:e40I04ValidateScenarioPackage` | Cyclomatic complexity, Function length | gocyclo 14, funlen 78 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go:e40I04ValidateStageMatrix` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 20, funlen 75, depth 5 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go:e40I04ValidateFinalPredicate` | Cyclomatic complexity, Function length | gocyclo 20, funlen 69 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go:e40I04ValidateExpectedEntityGraph` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 59, funlen 177, depth 8 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i04_scenario_contract_test.go:TestExpectedEntityGraph` | Cyclomatic complexity, Function length | gocyclo 51, funlen 415 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i05_stage_evidence_contract_test.go:TestTC042_I05StageEvidenceContract` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 99, funlen 559, depth 6 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i05_stage_evidence_contract_test.go:e40I05ValidateBundle` | Cyclomatic complexity, Function length | gocyclo 30, funlen 120 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i05_stage_evidence_contract_test.go:e40I05ValidateRoots` | Cyclomatic complexity, Function length | gocyclo 12, funlen 51 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i05_stage_evidence_contract_test.go:e40I05ValidateArtifacts` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 18, funlen 62, depth 5 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i05_stage_evidence_contract_test.go:e40I05ValidateTimeLedger` | Cyclomatic complexity, Function length | gocyclo 23, funlen 87 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i05_stage_evidence_contract_test.go:e40I05CollectExercisedVocab` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 29, funlen 62, depth 8 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:TestTC052_I06ProductDesignReplayContract` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 136, funlen 764, depth 6 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:e40I06ValidateDocument` | Cyclomatic complexity | gocyclo 11 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:e40I06ValidateBundleBody` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 30, funlen 113, depth 5 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:e40I06ValidateArtifactRecords` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 20, funlen 58, depth 5 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:e40I06ValidateInteractionProxies` | Cyclomatic complexity, Function length | gocyclo 19, funlen 57 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:e40I06ValidateTerminalOutcome` | Cyclomatic complexity | gocyclo 12 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:e40I06ValidateArtifactConsumptionAgainstLedger` | Cyclomatic complexity | gocyclo 11 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i06_product_design_replay_contract_test.go:e40I06ValidateResponseReferences` | Cyclomatic complexity, Function length | gocyclo 13, funlen 53 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i07_lifecycle_run_contract_test.go:TestTC061_I07LifecycleRunContract` | Cyclomatic complexity, Function length | gocyclo 11, funlen 131 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i08_lifecycle_evaluation_contract_test.go:TestTC067_I08LifecycleEvaluationContract` | Cyclomatic complexity, Function length | gocyclo 32, funlen 103 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `tests/contracts/e40_i08_lifecycle_evaluation_contract_test.go:validateI08Record` | Cyclomatic complexity, Function length, Nesting depth | gocyclo 32, funlen 67, depth 5 | Pre-existing `benchcontracts` oracle function capped with inline `//nolint` post-TD-279. | Architect, 2026-12-17, TD-279 decision note 8091. Growth requires a new decision. |
| `internal/services/viewer_service.go` | File length | 2,867 lines | Pre-existing `ViewerService` file capped pre-E44 decomposition; TD-286 shrinks the file and extracts new scope code into `file_scope_policy.go` and `viewer_file_scope.go`. Superseded when Epic E44 decomposes `viewer_service.go`. | Architect, 2026-12-21, TD-286 decision note 8539. Growth requires a new decision. |
| `internal/services/viewer_service.go:Hierarchy` | Cyclomatic complexity, Function length | gocyclo 45, funlen 238 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-286 decision note 8539. Growth requires a new decision. |
| `internal/services/viewer_service.go:applyTagsToHierarchy` | Cyclomatic complexity, Function length | gocyclo 27, funlen 76 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-286 decision note 8539. Growth requires a new decision. |
| `internal/services/viewer_service.go:pruneHierarchy` | Cyclomatic complexity, Function length | gocyclo 27, funlen 93 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-286 decision note 8539. Growth requires a new decision. |
| `internal/services/viewer_service.go:resolveEntityID` | Cyclomatic complexity, Function length | gocyclo 23, funlen 77 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-286 decision note 8539. Growth requires a new decision. |
| `internal/services/viewer_service.go:resolveFilePath` | Cyclomatic complexity, Function length | gocyclo 31, funlen 98 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-286 decision note 8539. Growth requires a new decision. |
| `internal/services/viewer_service.go:FeatureTasks` | Cyclomatic complexity, Function length | gocyclo 34, funlen 125 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-286 decision note 8539. Growth requires a new decision. |
| `internal/services/sprint_service.go` | File length | 3,831 lines | Pre-existing `SprintService` file capped pre-E44 decomposition (shrunk from 3,941 lines); TD-287 extracts new atomic TX logic into `sprint_atomic_tx.go`. Superseded when Epic E44 decomposes `sprint_service.go`. | Architect, 2026-12-21, TD-287 decision note 8540. Growth requires a new decision. |
| `internal/services/sprint_service.go:AddEntityToSprint` | Cyclomatic complexity, Function length | gocyclo 29, funlen 131 | Touched TX caller shrunk from baseline (gocyclo 39, 212 raw lines) by delegating override/shift TX logic to `sprint_atomic_tx.go`; full decomposition deferred to E44. | Architect, 2026-12-21, TD-287 decision note 8540. Growth requires a new decision. |
| `internal/services/sprint_service.go:buildOrderedView` | Cyclomatic complexity | gocyclo 18 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-287 decision note 8540. Growth requires a new decision. |
| `internal/services/sprint_service.go:ReorderAssignment` | Cyclomatic complexity, Function length | gocyclo 21, funlen 113 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-287 decision note 8540. Growth requires a new decision. |
| `internal/services/sprint_service.go:BulkAddToSprint` | Cyclomatic complexity, Function length | gocyclo 42, funlen 168 | Untouched pre-existing function capped with inline `//nolint` pre-E44 decomposition. | Architect, 2026-12-21, TD-287 decision note 8540. Growth requires a new decision. |
| `internal/services/sprint_service.go:CloseSprintWithCarryover` | Cyclomatic complexity, Function length | gocyclo 27, funlen 130 | Touched TX caller shrunk from baseline (gocyclo 38, 190 raw lines) by delegating `nextPlanningSprintTx` and carryover append/renumber logic to `sprint_atomic_tx.go`; full decomposition deferred to E44. | Architect, 2026-12-21, TD-287 decision note 8540. Growth requires a new decision. |

## Related Project Guidance

These are intentionally outside coding standards:

| Topic | Location |
|-------|----------|
| Agent entry point and repo navigation | [CLAUDE.md](../../CLAUDE.md) |
| Tool-neutral agent pointer | [AGENTS.md](../../AGENTS.md) |
| Build/test workflow and Shark task lifecycle | [.claude/rules/development-workflows.md](../../.claude/rules/development-workflows.md) |
| Architecture boundaries and service-layer rules | [.claude/rules/architecture.md](../../.claude/rules/architecture.md) |
| CLI command implementation rules | [.claude/rules/cli/commands.md](../../.claude/rules/cli/commands.md) |
| Service design rules | [.claude/rules/services/service-design.md](../../.claude/rules/services/service-design.md) |
| Test architecture rules | [.claude/rules/testing/architecture.md](../../.claude/rules/testing/architecture.md) |
| Durable architecture overview | [architecture-overview.md](architecture-overview.md) |

## Core Go Standards

### Formatting

**Rule**: Run `gofmt` on all Go code.

**Why**: Formatting should be mechanical and consistent.

**Enforce**: `make fmt`

```bash
make fmt
```

**Rule**: Packages need package-level documentation when they expose reusable behavior.

**Why**: Package docs make boundaries discoverable.

```go
// Package repository provides data access helpers for task entities.
package repository
```

### Naming

**Rule**: Use MixedCaps for Go identifiers. Do not use underscores in identifiers.

```go
// Good
type TaskRepository struct{}
func getByID() {}

// Bad
type task_repository struct{}
func get_by_id() {}
```

**Rule**: Test files must use the `_test.go` suffix.

```text
validator_test.go
```

**Rule**: Interface names should describe behavior. Use an `-er` name when it reads naturally, but do not force awkward names.

```go
type TaskReader interface {
    GetByKey(ctx context.Context, key string) (*models.Task, error)
}
```

Avoid `TaskRepositoryInterface`.

### Error Handling

**Rule**: Wrap errors with context at boundaries using `fmt.Errorf` and `%w`.

```go
if err := task.Validate(); err != nil {
    return fmt.Errorf("validate task: %w", err)
}
```

**Rule**: Define expected sentinel errors as package-level variables with an `Err` prefix.

```go
var ErrInvalidTaskStatus = errors.New("invalid task status")
```

**Rule**: Use typed errors when callers need structured branching.

```go
type ValidationError struct {
    Field string
    Msg   string
}
```

**Rule**: Check errors with `errors.Is` or `errors.As`. Never string-match error messages.

**Rule** (proposed — confirm): When adding a sentinel classification to a
lower-level error, preserve the original cause for `errors.Is` and `errors.As`.

```go
if errors.Is(err, ErrInvalidTaskStatus) {
    return fmt.Errorf("status rejected: %w", err)
}
```

**Rule**: Never ignore errors. Use `_` only with a comment explaining why the error is impossible or intentionally irrelevant.

**Rule** (proposed — confirm): After the primary command result is determined, attempt an advisory diagnostic once on its designated stream. Explicitly discard a write error with a local comment explaining why that failure cannot affect the primary result.

```go
id, err := result.LastInsertId()
if err != nil {
    return fmt.Errorf("get last insert id: %w", err)
}
```

### Context

**Rule**: `context.Context` is the first parameter for operations that can block, perform IO, or call another layer.

```go
func (r *TaskRepository) GetByKey(ctx context.Context, key string) (*models.Task, error)
```

**Rule**: Do not store `context.Context` in structs.

**Rule**: Use context for cancellation, deadlines, and request-scoped values only. Do not use context for dependency injection.

**Rule**: CLI commands and handlers should create or inherit a bounded context and pass it down.

**Rule** (proposed — confirm): After acquiring a lease, pass its cancellation
context to setup operations. Bound cleanup and any independent rollback.

```go
ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
defer cancel()
```

### Constants and Enums

**Rule**: Use typed constants for status values and other constrained sets. Avoid magic strings in comparisons.

```go
type TaskStatus string

const (
    TaskStatusTodo       TaskStatus = "todo"
    TaskStatusInProgress TaskStatus = "in_progress"
    TaskStatusCompleted  TaskStatus = "completed"
)

if task.Status == TaskStatusInProgress {
    // ...
}
```

### Structs and Receivers

**Rule**: Struct tags must be explicit and consistent for serialized or persisted fields.

```go
type Task struct {
    ID     int64      `json:"id" db:"id"`
    Title  string     `json:"title" db:"title"`
    Status TaskStatus `json:"status" db:"status"`
}
```

Use response DTOs when API/CLI output needs differ from the domain model.

**Rule**: Use pointer receivers for methods that modify state or operate on large structs.

```go
func (r *TaskRepository) Create(ctx context.Context, task *models.Task) error
```

### Documentation

**Rule**: Exported functions and types must have doc comments that start with the exported name.

```go
// ValidateTaskKey validates the task key format.
func ValidateTaskKey(key string) error
```

### Code Hygiene

**Rule**: Prefer early returns over deep nesting.

```go
if err != nil {
    return err
}

// main path
```

**Rule**: Use named return values only when they clarify the API.

**Rule**: Avoid generic `utils` packages. Put helpers near the behavior they support unless there is a proven cross-cutting concept.

## Definition of Done

Before code is complete:

```bash
make fmt
make vet
make lint
make test
```

Do not suppress warnings or skip tests without a documented reason.
