# E42-F01 Specification: Deterministic checks before review

**Parent epic**: [E42](../epic.md) §§2–4
**Feature research**: [research-report.md](research-report.md)
**Parent architecture**: [architecture.md](../architecture.md)
**Parent UAT**: [uat-plan.md](../uat-plan.md)

## Requirements

### Functional requirements

- **REQ-F-001 — Baseline-relative Go file check.** Provide a Make target that accepts a baseline commit and evaluates every changed candidate Go source file, including tests, in the complete current worktree (staged, unstaged, and untracked Go files). Non-Go artifacts are outside the file-length rubric and are not measured. Fail when a candidate Go file exceeds 500 logical lines, or when it grows while both baseline and candidate exceed 500. Permit an unchanged or shrinking legacy overage. Ignore deleted candidate paths. For renames compare the baseline source blob with the candidate destination blob. Count each newline-terminated line plus a nonempty final unterminated fragment.
- **REQ-F-002 — Safe changed-path handling.** Parse Git paths using NUL-delimited output and literal blob/path access. Spaces, tabs, and other valid path characters must not split or rewrite a path. Do not modify the caller's real Git index while constructing the candidate tree. Invalid baseline or candidate references fail with actionable diagnostics; an empty diff succeeds.
- **REQ-F-003 — Pre-review ordering.** The bug development prompt runs the baseline check before full quality-suite execution. Native result admission repeats it on a successful development-to-code-review transition; Rider independently runs it before applying that transition. A failing or unavailable check is parent-recorded through the configured `fail` route with bounded command output and baseline/candidate identity, and launches zero reviewers. Do not add this baseline-dependent check to `make lint`. *(Amendment 2026-12-28, `fix/local-quality-gate`: project-specific Go/Make precheck commands moved out of the generic bundled `bug/development.md` prompt into Shark's local `docs/architecture/tech-stack.md` `## Quality Gate`, verified together by `internal/templates/e42_development_prompt_test.go` and `internal/sharkdata/dogfood_standards_test.go`.)*
- **REQ-F-004 — Provider/model preflight.** Resolve the step’s configured provider through the same provider-to-dispatcher mapping used by worker launch, then before claim verify that the selected CLI executable is available and that the configured model is constructible through that dispatcher’s existing model selector. Reuse the exact selected dispatcher and model for launch. If the route is unsupported, executable missing, or selector cannot be constructed, fail before claim and report requested and effective route details without launching a worker. This local preflight does not claim to verify account credentials or remote model deployment availability; the repo has no shared capability catalog/API for those checks. Do not create a second provider catalog or provider-specific account probes.
- **REQ-F-005 — F01/F02 evidence contract.** Persist deterministic check identity, baseline, candidate/tree identity, changed paths, outcome, and bounded output. F01 verifies persistence and fresh CLI readback. F02 consumes the exact persisted check identity as an open-blocker fingerprint under staged I-01; keep the interaction open until F02's production consumer passes the shared contract test.

### Non-functional requirements

- **REQ-NF-001 — Deterministic behavior.** Identical baseline and candidate content produce identical counts and outcome on supported platforms.
- **REQ-NF-002 — Path safety.** Handle repository paths without shell interpolation or delimiter ambiguity; reject paths that escape repository context.
- **REQ-NF-003 — Bounded cost.** Inspect only changed file blobs; do not scan all tracked legacy files. Check time should remain lower than a full test suite or review dispatch.
- **REQ-NF-004 — Evidence integrity.** Bind check output to baseline and candidate identity so stale results cannot authorize a later candidate.

### Acceptance criteria

1. A test file growing from 498 to 508 lines fails; output identifies the path and both counts.
2. A 501-line file that grows to 502 fails; a 501-line file unchanged or shrinking to 500 passes.
3. A new 501-line file fails; a deleted over-limit file is ignored; only Git-detected renames meeting the 1% similarity threshold inherit the old blob baseline. Below-threshold additions remain new files and must meet the 500-line limit.
4. Files without a trailing newline count their final nonempty fragment. Empty files count as zero lines.
5. Paths with spaces, tabs, and supported non-ASCII names are processed as one path; malformed Git output fails closed.
6. A failing precheck in native Shark and Rider records failure evidence and launches zero reviewers, before the full-suite command.
7. A passing precheck permits subsequent suite/review steps; it does not itself claim the full gate passed.
8. Supported provider aliases resolve to the same dispatcher used for launch; missing executables and unconstructible model selectors stop before claim. Tests prove the exact selected dispatcher and model reach launch. Account credentials and remote deployment availability are outside this local preflight because no shared capability API exists.
9. Native admission persists candidate-bound check evidence and a fresh Shark CLI invocation reads back the exact fields. F02 can consume the stable check identity as an I-01 blocker fingerprint; F02 owns that consumer proof and I-01 closure.

### Out of scope

- Enforcing file length in baseline-free `make lint` or rewriting unrelated legacy files.
- Function-length checks, broad repository-wide cleanup, or changing the rubric’s 500-line threshold.
- New provider/model catalog or changing global fallback policy.
- F02 rework pause decisions (consumer); F01 only emits deterministic check evidence.
- Changing the full quality suite, reviewer rubric, or feature-level acceptance gates.

## Architecture

### Component changes

| Area | Expected change |
|---|---|
| Makefile and quality tooling | Add baseline-taking target and focused tests for thresholds, line endings, changed/deleted/renamed paths, and unusual filenames |
| Native changed-path/Git utilities | Reuse safe Git execution helpers where possible; read baseline/candidate blobs with NUL-safe path enumeration |
| Native result admission | In the shared gate-result boundary (`internal/runner/gate_ingest.go`), repeat the Go file check only for successful bug `development` → `code_review` results, before transition. On failure, persist a parent-generated configured `fail` result through the same gate boundary. |
| Native dispatch | In the shared runnable-action boundary (`internal/cli/commands/run_leases.go`), resolve the dispatcher and verify its executable/model-selector command construction before acquiring lease/claim |
| Gate evidence | Route a deterministic failure through existing gate-result evidence, bound to baseline and candidate/tree identity |
| Bug development prompt | State the worktree-candidate precheck command before the full suite, distinguish it from the edited-code limit, and require output evidence/no-review-on-failure |
| Rider run procedure | Independently run the precheck before applying successful development results; honor the native parent-generated failure result |
| F02 integration | Consume F01 persisted check identity per I-01; no rework policy is added here |

### Data model changes

No database table or migration is required. Extend the existing gate evidence payload only as needed to carry check name, baseline/candidate identity, changed paths, result, and bounded output. Workflow configuration already stores provider and model; no new route fields are planned.

### API and interface contracts

- Make interface: baseline commit argument; default candidate is the complete worktree tree (staged, unstaged, and untracked), with an explicit commit candidate available for verification. Exit success when no changed Go source file violates the baseline-relative limit; nonzero with actionable output on violation or invalid invocation. Success and failure diagnostics identify the baseline and candidate tree.
- Native dispatch interface: resolved workflow action, selected dispatcher, executable, and model-selector readiness; unsupported/local-unavailable route stops before claim/worker creation. Account and remote deployment state are not claimed.
- Gate evidence interface: stable check identity and candidate-bound result consumed by F02. Do not treat a check pass as full-gate success.

### Key decisions

1. **Use the project rubric's Go source scope and logical line semantics**: count Go production and test source only, including each newline-terminated line and any nonempty final fragment. Non-code artifacts are out of scope per the Craft Rubric and local coding standards.
2. **Compare blobs by changed path**: build an isolated candidate tree from the complete worktree using a temporary Git index, use NUL-delimited Git path data, ignore deleted destinations, and use Git's 1% similarity threshold for rename source/destination pairing. A below-threshold addition stays new and receives no legacy allowance. This permits genuine legacy shrinkage without permitting unrelated growth and leaves the caller's index untouched.
3. **Place the check at the correct candidate boundaries**: the development prompt checks before the full suite; native admission repeats it before transition to code review; Rider independently checks before applying the development result. Local provider-route readiness is checked before claim because the candidate code does not exist before development runs. Prompt instructions alone are not a control.
4. **Check local route readiness before claim**: avoids consuming a claim when the provider is unsupported, its executable is missing, or its configured selector cannot be constructed. This does not assert remote account or deployment availability.
5. **Reuse one route resolver**: the CLI’s provider-to-dispatcher map is the actual native resolution contract. Pass the selected dispatcher and configured model through preflight and use that dispatcher map for controller launch. Do not add a parallel provider catalog. The Tech Director decision records the explicit limit: no remote credential or model deployment check is claimed.

### Integration with existing code

- Quality limit: `internal/sharkdata/default_data/skills/quality/context/craft-rubric.md` (500 lines).
- Workflow action fields: `internal/config/workflow/schema.go` provider/model action schema.
- Pre-claim boundary: `internal/cli/commands/run_leases.go` resolved dispatch before lease acquisition.
- Candidate and review identity patterns: `internal/runner/bug_candidate.go`, `internal/runner/bug_review_evidence.go`.
- Existing gate result and evidence: `internal/gateresult/`, `internal/runner/` gate admission paths.
- Rider execution: `skills/shark-rider/verbs/run.md`; prompt: `internal/sharkdata/default_data/prompts/bug/development.md`.

## Cross-feature interactions

- **Produces**: staged I-01 — deterministic precheck evidence; consumer E42-F02. **F01 gate:** prove real gate-result persistence and fresh CLI readback. **F02 activation owner and closure key:** E42-F02 and T-E42-F02-001, which must extend the shared contract test through the production blocker-set reader. Keep I-01 open until that consumer proof passes. **Shared test pointer:** `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract`. **Shape source:** [architecture.md §4 Integration approach](../architecture.md#4-integration-approach).
- **Shape source**: [architecture.md §4 Integration approach](../architecture.md#4-integration-approach).

## Cross-epic integrations

None. [E42-cross-epic-map.md](../E42-cross-epic-map.md) identifies no X-## rows.
