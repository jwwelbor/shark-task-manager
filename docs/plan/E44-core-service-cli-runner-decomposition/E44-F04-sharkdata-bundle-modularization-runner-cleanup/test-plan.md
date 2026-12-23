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
| TC-F04-002 | `REQ-F-001`, `NFR-002` | Existing `internal/sharkdata/embed_test.go`, `overrides_status_test.go`, `override_baseline_test.go`, `shark_attack_test.go`, `internal/templates/*_test.go`, `internal/config/workflow/yaml_loader_test.go` | All pass untouched (`0` diff on frozen files) after `embed.go` 5-file split, `orchestrator_renderer.go` split, and constant deduplication. |
| TC-F04-003 | `REQ-F-002`, `CONTRACT-F04-002`, `NFR-003` | `internal/envelopeguards/guards_test.go#TestCheckBoundedText`, `#TestFindDuplicateJSONKey`, `#TestPatternsAndSubstrings` | Verifies exact byte bounds, 4-check precedence order (empty -> too long -> forbidden -> credential, no control-char check), credential/forbidden patterns, and nested/array/escaped duplicate JSON key detection. `TestDefectClassSweepNoGoPersistenceIntroduced` passes untouched. |
| TC-F04-004 | `REQ-F-002` | Existing `internal/models/question_test.go`, `internal/gateresult/*_test.go`, `internal/workercontrol/*_test.go`, `tests/contracts/e38_f09_interactions_test.go` | Exact error types and message strings preserved across all 3 consumers (including `e38_f09_interactions_test.go:1211,1233`). |
| TC-F04-005 | `REQ-F-003`, `CONTRACT-F04-003` | `internal/runner/dispatcher_preflight_test.go` & `internal/cli/commands/run_leases_preflight_test.go` | Accepts `""`, `low`, `medium`, `high`, `xhigh` (incl. case/whitespace normalization); rejects invalid effort and raw `\x00` in `Model` or `Effort` on both `ClaudeDispatcher` and `CodexDispatcher`; rejects invalid credential-bearing `Effort` pre-claim in `run_leases.go` with credentials redacted by `routeDiagnosticText`. |
| TC-F04-006 | `REQ-F-004`, `I-02`, `I-04`, `NFR-004` | `tests/contracts/e44_f04_interactions_test.go#TestTC_I02_SharkValidateAndRunPreflight`, `#TestTC_I04_ConsumerRoundTrip` + `make test-bench` | Exercises `I-02` (missing `question.yaml` via `shark validate`, credential-bearing invalid `Effort` pre-claim via `run_leases.go` with `X-08` stdout purity) and `I-04` (`PlanHierarchyService.DescribeDispatchableChildren` seam + `envelopeguards` + `gatepersist`/key checks); `B127`/`B128` and `X-06`–`X-14` `make test-bench` pass green. |

## 2. Verification Matrix

- **Static & Structural Gates:**
  - `make fmt && make lint && make lint-sqld && make lint-bench`
  - `make check-file-length BASELINE=3302001535d17587aa2e61d979e717f7fdfca4e2`
  - `wc -l internal/sharkdata/{embed_fs,validate_core,validate_workflow,validate_templates,validate_refs}.go` (each `<= 400` LOC)
  - `git diff --stat c31508dc -- <13 NFR-002 frozen files>` (empty output)
  - `grep -rn "internal/" internal/sharkdata/*.go internal/envelopeguards/*.go` (excluding `_test.go` — empty output)
- **Runtime & Dual-Backend Gates (with all 19 DB/auth env vars stripped & unreachable Turso URL for unit tests):**
  - `go test -race ./internal/sharkdata/... ./internal/envelopeguards/... ./internal/templates/... ./internal/config/workflow/... ./internal/models/... ./internal/gateresult/... ./internal/workercontrol/... ./internal/runner/... ./internal/cli/commands/...`
  - `go test -v ./tests/contracts -run "TestTC_I02_SharkValidateAndRunPreflight|TestTC_I04_ConsumerRoundTrip|TestE38F09"`
  - `make test-sqld` (`0` skips)
  - `make test-bench` (`X-06`–`X-14` green)

## 3. Edge Cases & Pitfalls Explicitly Tested

1. Missing `question.yaml` triggers `canonicalQuestionStepLiterals` skill warnings in addition to the missing-file error -> assert `IssueLevelError` with `Path == "workflow/question.yaml"`, not total issue count `== 1`.
2. `codex_dispatcher.go` formats with `%q` -> explicit `strings.IndexByte(..., 0) >= 0` check ensures raw `\x00` in `Model` or `Effort` is always caught on both dispatchers.
3. Credential-bearing invalid `Effort` (e.g., `password=secret123` or `bearer tok`) passed through `run_leases.go` must never leak raw secret text in returned error strings or stdout.
4. `EntityWorkflowFiles()` returns a defensive copy so caller mutation cannot corrupt `sharkdata` validation.
5. Zero `Sweep` or `Defect` word stems in production Go code under `internal/envelopeguards/`.
