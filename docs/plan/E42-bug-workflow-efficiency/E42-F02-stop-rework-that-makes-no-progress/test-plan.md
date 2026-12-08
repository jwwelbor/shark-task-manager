# E42-F02 Test Plan — Stop rework that makes no progress

## Scope and traceability

Sources: feature PRD, spec REQ-F-001..006 and REQ-NF-001..004, epic UAT plan UAT-01..03, plan §C, and I-01 interaction map. T001 owns blocker history and I-01; T002 owns phase/limit/reset; T003 owns native and Rider enforcement. Drift review found no out-of-scope task requirements; brief task specs omit some negative cases that this plan makes explicit. The four product critical-path files (D01, D02, roadmap, critical path) are absent. Proceed as the documented side quest authorized by Tech Director note 7459; claim no roadmap advancement.

## AC test matrix

| AC / requirement | Technique; ISO 25010 | Case, setup, expected result, edge cases | Caller-path contract and observability |
|---|---|---|---|
| AC-001 / REQ-F-001,002, NF-001..003 | Equivalence partitions of blocker-set relation; Reliability | TC-001 TestReworkProgressFromPersistedGateResults: real persisted histories {a,b}->{a} continue; unchanged, growing, cleared-then-returned, empty-on-fail, malformed, unreadable, and missing identity pause before another launch. Non-open findings do not contribute. Retry/replay neither consume a cycle nor erase history. | Production shark run through RunController and real SQLite gate persistence. Lowest seam: process observer/external worker. Forbid mocked persistence, blocker interpretation, role map or controller dispatch. Counterfactual: run-local-only state or unknown-as-empty would dispatch incorrectly. Observe rows, claims, launches and bounded pause output. |
| AC-002 / REQ-F-006, I-01 | Contract-surface enumeration; Reliability, Compatibility | TC-002 `TestE42I01_DeterministicCheckEvidenceContract` at exact shared pointer `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract`: F01 producer/readback through production blocker reader; exact `go-file-length-500` identity survives repeated failures; correction clears it; ordinary fingerprint is returned unchanged and distinct when no check identity exists. I-01 closed after all assertions passed. | Real CLI admission/apply-result, DB persistence, fresh CLI readback, production reader. No fake persistence/schema/fingerprint/blocker logic. Observe persisted record and decision. Counterfactual: omitted mapping or stale candidate would fail assertions. |
| AC-003 / REQ-F-003 | State-transition table; Reliability, Functional suitability | TC-003 TestReworkGoalPhaseRegressionStopsDispatch: execution/review→planning or research pauses before launch; planning→planning remains eligible only if strict progress passes; non-planning→execution control continues normally. | Production shark run transition path with real workflow config/status. No helper-only sole coverage. Observe phase transition, pause reason, zero subsequent claims/launches. Counterfactual: matching outcome names instead of phases misses renamed outcomes. |
| AC-004 / REQ-F-004, NF-001 | Boundary-value analysis; Reliability, Configurability | TC-004 TestReworkLimitResolutionAndBoundary: absent defaults to 3; positive workflow value accepted; step overrides workflow; reject zero, negative, malformed and overflow. Separate case: a newly introduced blocker pauses immediately as `no_progress` even below the limit. Ceiling case: with strictly shrinking, nonempty sets throughout, permit N eligible reworks and pause as `rework_limit` before launch N+1; cover N−1/N/N+1. | Load actual YAML through normal CLI path; temp project and DB. Do not inject resolved limit into evaluator. Observe effective limit, pause reason and launch count. Counterfactual: off-by-one/ignored override changes count; treating new identities as progress violates REQ-F-002. |
| AC-005 / REQ-F-004, NF-001 | State-transition/partition testing; Reliability | TC-005 TestHumanResumeResetsOnlyWithReason for bug and tech-debt: release/re-claim preserves history; explicit `shark status resume --reason` resets; empty/missing reason and config-only change do not; generic `shark create note --metadata` cannot forge a reset; a post-resume result begins a new window. Include marker and gate notes in the same timestamp second to prove ID ordering. | Real Shark CLI status/history and subsequent run against temp DB. No synthetic history list. Observe history and launch decision. Counterfactual: resetting on claim, generic marker metadata, timestamp ties, or absent reason authorizes excess rework. |
| AC-006 / REQ-F-005, NF-004 | Cross-surface contract and negative testing; Compatibility, Security | TC-006 TestReworkPauseConsistentAcrossNextRunApplyResultAndRider: same history yields same reason in shark next, shark run, --apply-result, and Rider; pause causes no new claim/launch. Credential-shaped/long finding text stays bounded and secret-safe in JSON, text, logs and handoff. | Actual native CLI and Rider pre-dispatch path; process observer/fake worker only. Forbid Rider recomputation or mocked native decision. Observe outputs, claims, launch recorder and log. Counterfactual: host-side duplicate logic disagrees or checks after claim. |
| AC-007 / REQ-F-002, NF-002 | Equivalence partitions; Reliability | TC-007 TestRetryAndReplayDoNotAdvanceReworkWindow: infrastructure retry with same operation digest and verified result replay neither increments consecutive rework nor erases blockers; next semantic rework compares against prior semantic result. | Production retry/replay and apply-result CLI, real persisted stores. No in-memory replay substitute. Observe operation/result history and worker count. Counterfactual: invocation counting hits limit early or replay reset permits endless rework. |
| AC-008 / all | End-to-end; Functional suitability, Reliability | TC-008 TestReworkStopGoldenPathForBugAndTechDebt: run bug and tech-debt golden paths through shrink, no-progress, recurrence, resume and ceiling using next/run/apply-result; assert decision, status, no launch after pause, valid continuation after progress/resume. Execute focused packages, required Python deep-review suites, make fmt, make lint, make test. | Built production CLI, temp DB/config and real worker process observer. No fake persistence/decision service. Observe statuses, gate results, claims, launches, bounded decision. Counterfactual: component-only tests miss broken routing. |

## Integration scenarios

I-01 is one shared TC-002, not twin producer/consumer tests. F01 producer → persisted result/readback → F02 production blocker reader. Activation/closure owner F02; closure key T-E42-F02-001. Status closed after all four producer/consumer proofs passed. Shape source: architecture.md §4 and spec REQ-F-006. Review basis: F01 conditional UAT report and Architect-approved F02 spec/interaction map. No X-## integration is declared. Epic scenarios UAT-01..03 cover deterministic failure/correction, unproductive rework, and replay without duplicate launch. Native path is persisted result → blocker decision → next/apply-result → controller; Rider consumes that decision before claim/launch.

## Test infrastructure

Follow SQLite contract harness tests/contracts/e42_interactions_test.go, existing contract helpers, internal/runner controller/bug recurrence tests, internal/config/workflow config validation tests, and Rider caller patterns in tests/contracts/e42_rider_tc007_test.go. Add focused helpers beside these suites. Use real temporary DB/config and fake workers only as process observers.

## Drift and coverage

T001→REQ-F-001/002/006 and AC-001/002/007; T002→REQ-F-003/004 and AC-003/004/005; T003→REQ-F-005 and AC-006/008. No extra task scope found. Each runtime case names technique, ISO characteristic, production entrypoint, allowed seam, forbidden mocks, counterfactual and observable result. TC-002 uses exact shared pointer and keeps staged I-01 explicit.

## Codex Test-Plan Red-Team

**Verdict:** PASS  
**Issues raised:** 0  
**Issues addressed before dev:** 0  
**Issues deferred:** 0

QA self-audit: all ACs map to concrete production-path cases; caller contracts and I-01 identity/ownership match the approved spec. No independent Codex red-team runner was available in this dispatch; this is not represented as an independent execution and remains visible to the feature gate reviewer.

## Verdict

**APPROVED** — every AC has planned coverage and caller-path contracts; I-01 is closed after TC-002 passed against production persistence and blocker interpretation for all four required cases.
