---
feature_key: E44-F04
epic_key: E44
title: sharkdata Bundle Modularization & Runner Cleanup
order: 4
size: 3
description: Split internal/sharkdata/embed.go (1,553 LOC) into 5 <=400-LOC validator files adding question.yaml to expectedWorkflowFiles, extract shared leaf package internal/envelopeguards across workercontrol/gateresult/models, widen DispatchPreflighter.Preflight to validate DispatchInput.Effort (note 8584), document formal deprecation boundary for outcome_routing.go preserving 44 test files, and keep B127/B128 and X-06..X-14 make test-bench guards green.
---

# sharkdata Bundle Modularization & Runner Cleanup

Triggered by `shark validate`, `shark init` / `shark upgrade` bundle checks, `gate_result_v1` / `workercontrol` / `Question` envelope validation, and `shark run` pre-claim route preflight and stage dispatch along `internal/sharkdata/*.go`, `internal/envelopeguards/*.go`, `internal/workercontrol/envelope.go`, `internal/gateresult/{gateresult,text}.go`, `internal/models/question.go`, `internal/runner/{dispatcher,claude_dispatcher,codex_dispatcher,outcome_routing,controller_question}.go`, and `internal/cli/commands/run_leases.go`, this feature decomposes `internal/sharkdata/embed.go` (1,553 LOC) into 5 cohesive `<= 400`-LOC files with deduplicated validator constants and adds `"question.yaml"` to `expectedWorkflowFiles` so all 8 per-entity workflow YAML files are checked, extracts a zero-domain-import leaf package `internal/envelopeguards` replacing duplicated bounds and redaction constants across `internal/workercontrol`, `internal/gateresult`, and `internal/models/question.go`, widens `runner.DispatchPreflighter` to `Preflight(input DispatchInput) error` validating executable lookup, `action.ValidEffortLevels` (`"" | "low" | "medium" | "high" | "xhigh"`), and `BuildCommand(DispatchInput{Model, Effort})` NUL-byte/quoting safety before claim acquisition in `ClaudeDispatcher`, `CodexDispatcher`, and `run_leases.go` (note `8584`, preserving `routeDiagnosticText` credential redaction), retains legacy runner text outcome parsing (`outcome_routing.go` + `controller_question.go`) behind a formal documented deprecation boundary accounting for its 33 `internal/runner/` and 11 `tests/contracts/` test files, and preserves `B127`/`B128` regression guards (already `resolved` in PR #338, `e3337845`). Execution order: 4. Prerequisites: `E44-F01` (`I-02`) and `E44-F03` (`I-04`). Complete UAT: `UAT-04`, `UAT-05` (`X-06`–`X-14` `make test-bench`). Outputs for consumers: modular validator and runner baseline with zero monoliths `> 500` LOC and preserved benchmark contracts. Consumes: I-02 (shape source: `architecture.md §3.4 Bundle Validation, Shared Envelope Bounds, and Runner Preflight/Outcome Contracts`), I-04 (shape source: `architecture.md §3.3 Consolidated Aggregate Transitions, Set-Oriented Cascade Hierarchy, and Workflow Status Queries`). Validates: X-07, X-08, X-11, X-12, X-13 (preserved `make test-bench` runner/sharkdata contracts).

- **Epic PRD**: [epic.md](../epic.md)
- **E44 Architecture**: [architecture.md](../architecture.md)
- **Interaction Map**: [E44-interaction-map.md](../E44-interaction-map.md)
- **Cross-Epic Map**: [E44-cross-epic-map.md](../E44-cross-epic-map.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
