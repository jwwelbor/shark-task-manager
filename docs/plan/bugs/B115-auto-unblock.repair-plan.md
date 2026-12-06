---
bug_key: B115
document_type: bug_repair_plan
revision: 1
review_baseline: 55761d4d0a2384a6d116dab7e7b398b1c013c64b
---

# B115 repair plan: connect dependency blocking to task regression

Status: proposed, pending independent review. Preserve this revision unchanged after approval. Record evolving results in [the separate evidence record](B115-auto-unblock.evidence.md). A material change needs a new revision and independent review. Diagnosis changes invalidate this plan and downstream evidence; candidate changes invalidate review and QA. Reuse unchanged valid evidence. Missing external evidence is blocked, not acceptance.

## Diagnosis and boundaries

The [research report](B115.research-report.md) reproduces the CLI transition in a disposable database: a prerequisite's terminal-to-nonterminal transition leaves its dependent unblocked and without a reason. `TaskService.transitionStatus` calls the task adapter and `StatusUpdateRawWithTx`, but no production caller invokes the separate `ReopenTaskWithAutoBlock*` writer. Completion only releases blocked tasks with a recognized dependency reason and all dependencies terminal. Full-row writes or external data can already contain such markers; the finding is absence of an in-repository generator on the production transition path, not impossibility of every unblock.

Entry points include `status set`, `task set-status`, `task next-status`, HTTP task transition and viewer mutation. They converge on the task service and adapter; guarded review-rework and the aggregate transaction are also boundaries. Existing repository reopen methods write the prerequisite and its history themselves: invoking them after the normal update would duplicate the mutation. See `internal/services/task_service.go`, `internal/api/task_handler.go`, `internal/api/viewer/mutation_service.go`, `internal/cli/commands/{status_group,task,task_next_status}.go`, and `internal/repository/task/{repository,dependency}.go`.

## Proposed decision (ADR)

**Context:** Regression of a prerequisite needs to make its nonterminal dependents ineligible for work without erasing independently imposed holds. Completion must reverse only eligible dependency blocks. Transactions and workflow policy already exist.

**Decision:** Extend the existing service-coordinated, transaction-aware status update to detect an actual terminal-to-nonterminal regression using the caller-resolved task workflow policy. Within the same transaction, traverse incoming dependency edges and establish dependency blocks for nonterminal, not-already-blocked dependents. Extract or compose the existing dependency cascade so it does not update the prerequisite a second time. Traverse through already blocked nodes without replacing their status, reason, timestamp or history; visit each node once. Do not block terminal dependents or traverse through them. Preserve both legacy JSON dependencies and relationships, deduplicate edges, and discover tasks across features within the same epic for both block and unblock. Do not expand cross-epic behavior. On completion, continue to release only a recognized dependency block whose every direct dependency is terminal. In a chain A → B → C, completing A releases B when eligible; C remains blocked until B reaches a terminal state. Missing dependencies remain unsatisfied; malformed legacy dependency data must not silently authorize a release.

**Rationale:** This uses existing workflow semantics, storage and transaction rather than a second independent reopen. Do not copy arbitrary transition reasons into dependency markers or remove the prefix guard: either conflates manual and dependency holds. A new provenance schema is outside this repair. Historic prefix-based markers remain accepted for compatibility; a historic manual reason that happens to use a reserved prefix is indistinguishable from a dependency marker. Do not claim this ambiguity is solved. For new manual blocks ensure the production transition cannot accidentally persist a stale dependency marker as a manual hold; preserve manual status and reason. If an unambiguous solution requires changing the historical marker contract, stop for a new plan and owner disposition.

**Consequences:** Same-epic cross-feature dependents become visible to the existing automatic behavior; cross-epic expansion and migration of historical provenance are excluded. A transaction error must roll back the prerequisite, dependents, history, and aggregate updates together. No new privilege or external service is introduced; use parameterized queries and existing authorization/validation. Propagate errors and do not report success on partial work.

## Scope and preserved behavior

Production scope: task service and transaction adapter, task repository status update and dependency discovery/cascade, status policy parameters and the minimum required wiring. Split edited files as required by quality limits rather than add exemptions. Tests may add focused service, repository and production-entry integration coverage using isolated databases. CLI parsing/output changes, B101's parser repair, B114's hardcoded label, cross-epic expansion, notifications and schema migration are out of scope.

Preserve validation, force/reason and guarded stale-write checks; caller-supplied terminal, blocked and recovery statuses; legacy prefix compatibility; `blocked_at`/reason cleanup, unblock history and returned keys; terminal-dependent exclusion; aggregate refresh, one prerequisite history record, and output/message shapes. Same-status and nonterminal-to-nonterminal transitions must not initiate a reopen cascade. Preserve independent manual holds, including a task already manually blocked when its prerequisite regresses.

## Assertions

- **A1 Production path:** In a disposable project/database, create A and dependent B through supported CLI, complete A, regress it through the real status transition, and verify B receives the configured dependency block and marker. Complete A through the same service path and verify B reaches the configured recovery status, reason and timestamp clear, one unblock history entry and the returned key. Show the regression fails on baseline and passes on candidate. Exercise HTTP/viewer wiring and the guarded adapter with focused integration or service tests, including non-forced validation and force-reason behavior.
- **A2 Holds and prefixes:** A manually blocked B with nondependency reason, including null reason, retains status, reason, timestamp and history across A regression and completion. New manual blocking cannot retain a stale machine marker; historical recognized markers for both prefixes remain eligible when dependencies are satisfied. Explicitly document the reserved-prefix historical ambiguity; do not assert provenance can be inferred from identical strings.
- **A3 Graph and policy:** Cover legacy JSON, relationships, both together without duplicate writes, same-feature and same-epic cross-feature edges, repeated regressions, diamond and cycle termination, terminal-dependent exclusion, multiple prerequisites in both completion orders, and A → B → C recovery as described above. Confirm no newly expanded cross-epic cascade. Custom terminal/blocked/recovery statuses control all paths; nonterminal-to-nonterminal and no-op transitions do not cascade. Missing dependency stays blocked and malformed dependency data cannot unblock it.
- **A4 Atomicity and guards:** Inject failure after prerequisite update and during dependent/history/aggregate work; assert all writes roll back. Exercise caller-owned and repository-owned transactions, guarded stale update, and concurrent/repeated transition behavior without duplicate history or lost holds. Assert one prerequisite history record and one record per actual dependent transition.
- **A5 Compatibility:** Existing unblock tests and B101 output contract tests pass; returned keys and service message/CLI JSON shape remain unchanged. No completion event produces a false unblocked key. Preserve legacy helper callers and default status behavior where no policy is supplied.
- **A6 Quality and review:** Run `make fmt && make lint && make test`, report failures or skips, and measure edited/new Go files and functions against `docs/architecture/coding-standards.md` and `internal/sharkdata/default_data/skills/quality/context/craft-rubric.md`; no silent exception. Compare the complete candidate diff with the exact baseline below and audit every production transition entry point. Record commands, test results, candidate commit, and limitations in the evidence record. Review and QA bind to that candidate.

## Authority and prior findings

| Source | Application |
|---|---|
| [B115 bug](B115.md), [research](B115.research-report.md), B115 research note 6168 | Current diagnosis and requirement to cover manual holds, cross-feature and transitive recovery. The report's approach is a recommendation, not an approval. |
| [E10-F06 feature](../E10-advanced-task-intelligence-context-management/E10-F06-auto-unblock-on-dependency-completion/feature.md) | Feature document is draft, but specifies the existing intended compatibility contract: dependency markers, all dependencies, manual hold exclusion, provenance, output and cross-epic exclusion. Its literal completed/archived/todo examples are generalized by existing caller-resolved workflow policy, not hardcoded again. |
| [B101 plan](B101.repair-plan.md), [review](B101.plan-review-r1.md) and [research](B101.research-report.md) | The approved B101 plan addresses output parsing and explicitly excludes this reachability defect; preserve its message and output contract. It does not decide B115's repair. |
| B114 bug | Tracks the independent hardcoded output label; no disposition of this defect. |
| `.claude/rules/architecture.md`, `development-workflows.md`, `docs/architecture/coding-standards.md` | Service orchestration, transaction ownership, quality gate and edited-file limits apply. Existing repository logic is legacy; do not add business policy to CLI. |

The tracked files `B115.repair-plan.md` and `B115.repair-plan-evidence.md` concern a different project's file-publication bug that shares this key. They are not authority for task dependency behavior and are preserved. No conflicting owner decisions were found in the explicit B115 research references and related-document lookups.

## Coverage index

Each evidence link is a mutable record, initially pending; no planned assertion is presented as executed evidence.

| ID | Obligation | Authoritative source | Production caller or boundary | Planned change | Assertions | Evidence |
|---|---|---|---|---|---|---|
| O1 | Reachable dependency marker and completion recovery | B115; E10-F06 stories 1–2 | CLI/API/viewer → task service → raw update | Atomic regression cascade | A1, A3 | [O1](B115-auto-unblock.evidence.md#o1) |
| O2 | Independent manual holds and historical markers | E10-F06 story 3 and detection; B115 research | Block and unblock eligibility | Preserve existing holds and prefixes; prevent stale new marker | A2, A4 | [O2](B115-auto-unblock.evidence.md#o2) |
| O3 | Complete same-epic dependency discovery, all dependencies; no cross-epic expansion | E10-F06 algorithm/out of scope; B115 research and note 6168 | Legacy JSON and relationship graph | Deduplicated traversal and completion discovery | A3 | [O3](B115-auto-unblock.evidence.md#o3) |
| O4 | Workflow policy, history, atomicity, validation and aggregate consistency | B115 research; architecture rule; E10-F06 algorithm | Task adapter, guarded raw update, aggregate transaction | Carry policy and transaction; no duplicate reopen | A1, A3, A4 | [O4](B115-auto-unblock.evidence.md#o4) |
| O5 | Existing keys, output and compatibility | E10-F06 story 4; B101 approved plan and review | Service result, CLI output and repository API | Preserve interfaces and output | A1, A5 | [O5](B115-auto-unblock.evidence.md#o5) |
| O6 | Quality limits and gate; no unauthorized scope | development workflow, coding standards, craft rubric | Edited production/test files | Split files as needed; focused tests and gate | A6 | [O6](B115-auto-unblock.evidence.md#o6) |

## Review baseline

`55761d4d0a2384a6d116dab7e7b398b1c013c64b`, the merge base of this branch and `origin/main` at planning time; `origin/main` resolves to the same commit. The branch above that baseline contains only B113 and B115 research documents, with no production changes. Plan review must independently verify the full hash and compare against it; subsequent development, review and QA must retain this baseline even if main moves.
