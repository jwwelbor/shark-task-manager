---
feature_key: E44-F04
epic_key: E44
title: sharkdata Bundle Modularization & Runner Cleanup — Test Plan
last_updated: 2026-12-23
---

# E44-F04 Test Plan: sharkdata Bundle Modularization & Runner Cleanup

## 1. Test Cases

| Test Case ID | Req / Contract | Test File & Function | Expected Behavior |
|---|---|---|---|
| TC-F04-001 | `REQ-F-001`, `CONTRACT-F04-001` | `internal/sharkdata/validate_workflow_test.go#TestEntityWorkflowFiles_IncludesAllEight` & `#TestValidateAt_MissingQuestionYAML` | `EntityWorkflowFiles()` returns all 8 canonical `(Slot, Filename)` pairs (including `question.yaml`) as a defensive copy; `ValidateAt` passes on default bundle; removing `question.yaml` emits an `IssueLevelError` with `Path == "workflow/question.yaml"`. |
| TC-F04-002 | `REQ-F-001`, `NFR-002` | `internal/cli/commands/sharkdata_validate_test.go#TestRunSharkValidate_ExitCodesTextAndJSON` + existing `internal/sharkdata/{embed,overrides_status,override_baseline,shark_attack}_test.go`, `internal/templates/*_test.go`, `internal/config/workflow/yaml_loader_test.go` | `shark admin validate-data` returns typed exit code `1` in both text and `--json` modes when validation errors exist (single JSON object with `"ok": false` on stdout in `--json` mode). All frozen test files pass untouched (`0` diff) after `embed.go` 5-file split, `overrides_status.go` decomposition, `orchestrator_renderer.go` split, and constant deduplication. |
| TC-F04-003 | `REQ-F-002`, `CONTRACT-F04-002`, `NFR-003` | `internal/envelopeguards/guards_test.go#TestCheckBoundedText`, `#TestFindDuplicateJSONKey`, `#TestPatternsAndSubstrings` | Verifies exact byte bounds, exact 4-check precedence order (`not trimmed` -> `invalid UTF-8` -> `out of bounds [minBytes, maxBytes]` -> `forbidden content`), credential/forbidden patterns, and nested/array/escaped duplicate JSON key detection. `TestDefectClassSweepNoGoPersistenceIntroduced` passes untouched. |
| TC-F04-004 | `REQ-F-002` | `internal/models/question_bounded_text_test.go`, `internal/gateresult/text_test.go`, `internal/workercontrol/envelope_bounded_text_test.go` + existing `question_test.go`, `gateresult/*_test.go`, `workercontrol/*_test.go`, `tests/contracts/e38_f09_interactions_test.go` | Asserts exact `"must be trimmed"` and `"must be valid UTF-8"` error messages (plus bounds and forbidden-content messages) in all 3 packages, preserving exact error types and `e38_f09_interactions_test.go` (`TestTCSEC01_01*`, `TestTCSEC01_02*`). |
| TC-F04-005 | `REQ-F-003`, `CONTRACT-F04-003` | `internal/runner/dispatcher_preflight_test.go#TestDispatchPreflight_EffortAndNULSafety` & `internal/cli/commands/run_leases_preflight_test.go#TestPreflightRunnableActionRoute_RedactsCredentialEffort` | Accepts `""`, `low`, `medium`, `high`, `xhigh` (incl. case/whitespace normalization); rejects invalid effort and raw `\x00` in `Model` or `Effort` on both `ClaudeDispatcher` and `CodexDispatcher`; rejects invalid credential-bearing `Effort` pre-claim in `run_leases.go` with credentials redacted by `routeDiagnosticText`. |
| TC-F04-006 | `REQ-F-004`, `I-02`, `I-04`, `X-07`, `X-08`, `X-11`, `X-12`, `X-13`, `NFR-004` | `tests/contracts/e44_f04_interactions_test.go#TestTC_I02_SharkValidateDataAndRunPreflight`, `#TestTC_I04_ConsumerRoundTrip` + producer tests + `make test-bench` | Exercises `I-02` (missing `question.yaml` via `shark admin validate-data` in both text and `--json` modes asserting exit `1` and `workflow/question.yaml` error, plus `run_leases.go` credential-bearing invalid `Effort` pre-claim with `X-08` stdout purity) and `I-04` (`PlanHierarchyService.DescribeDispatchableChildren` seam + `envelopeguards` + `gatepersist`/key checks); `B127`/`B128` and `X-06`–`X-14` `make test-bench` pass green. |

## 2. Verification Matrix

- **Static & Structural Gates:**
  - `make fmt && make lint && make lint-sqld && make lint-bench`
  - `make check-file-length BASELINE=3302001535d17587aa2e61d979e717f7fdfca4e2`
  - `wc -l internal/sharkdata/{embed_fs,validate_core,validate_workflow,validate_templates,validate_refs}.go` (each `<= 400` LOC)
  - `git diff --stat c31508dc -- <13 NFR-002 frozen files>` (empty output)
  - `grep -rn "internal/" internal/sharkdata/*.go internal/envelopeguards/*.go` (excluding `_test.go` — empty output)
- **Runtime & Dual-Backend Gates (with all 19 DB/auth env vars stripped & unreachable Turso URL for unit tests):**
  - `go test -race ./internal/sharkdata/... ./internal/envelopeguards/... ./internal/templates/... ./internal/config/workflow/... ./internal/models/... ./internal/gateresult/... ./internal/workercontrol/... ./internal/runner/... ./internal/cli/commands/... ./internal/services/... ./internal/gatepersist/...`
  - `go test -v ./tests/contracts -run "TestTC_I02_|TestTC_I04_|TestTCSEC01"`
  - `make test`
  - `make test-sqld` (`0` skips)
  - `make test-bench` (`X-06`–`X-14` green)

## 3. Edge Cases & Pitfalls Explicitly Tested

1. Missing `question.yaml` triggers `canonicalQuestionStepLiterals` skill warnings in addition to the missing-file error -> assert `IssueLevelError` with `Path == "workflow/question.yaml"`, not total issue count `== 1`.
2. `shark admin validate-data --json` previously exited `0` even with `"ok": false` -> verify typed exit code `1` AND single valid JSON object on stdout.
3. Removing trim or valid-UTF-8 checks from `CheckBoundedText` was not caught by existing suites -> new dedicated unit tests assert exact `"must be trimmed"` and `"must be valid UTF-8"` error strings in `models`, `gateresult`, and `workercontrol`.
4. `codex_dispatcher.go` formats with `%q` -> explicit `strings.IndexByte(..., 0) >= 0` check ensures raw `\x00` in `Model` or `Effort` is always caught on both dispatchers.
5. Credential-bearing invalid `Effort` (e.g., `password=secret123` or `bearer tok`) passed through `run_leases.go` must never leak raw secret text in returned error strings or stdout.
6. `EntityWorkflowFiles()` returns a defensive copy so caller mutation cannot corrupt `sharkdata` validation.
7. Zero `Sweep` or `Defect` word stems in production Go code under `internal/envelopeguards/`.
