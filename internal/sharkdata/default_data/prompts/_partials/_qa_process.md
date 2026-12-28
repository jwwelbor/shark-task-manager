{{define "_qa_process_body"}}{{include: skills/quality/SKILL.md}}

READ:
(1) Entity specification at {{.file_path}} for acceptance criteria and scope
(2) Applicable feature test plan or regression test expectations for test cases
(3) Applicable feature spec or bug research report for intent
(4) Code review report from {{.review_base}}code-review-*-{{.id}}.md
(5) Implementation code and existing test results
(6) The complete changed scope, inspected directly from Git: `git status --short`,
    `git diff` (working tree) and `git diff <merge-base>..HEAD`, using the merge
    base the code review report records. Select tests from that changed-file
    list; a change the report does not cover cannot satisfy QA.

SCOPED TEST RUN (single pass; do NOT run the full suite):

The full integration suite may have pre-existing failures unrelated to any single task. Running it adds significant wall time and produces noise that obscures real regressions. Instead:

1. **Quality gates (always run, fast):** run any stage-applicable pre-checks plus the project's format and lint commands as documented in the **Quality Gate** section of `docs/architecture/tech-stack.md` (reconciled with the project's agent instructions (`CLAUDE.md`, `AGENTS.md`), `docs/architecture/coding-standards.md`, and `docs/architecture/test-gate.md` to run any additional mandatory fast gates and surface conflicts; or, when that section is missing or a placeholder, from those sources or the repository's documented build/task targets in that order).

2. **Targeted unit tests (always run):**
   - Identify changed source files from the Git scope above AND from the entity scope
   - Map each changed source file to its test counterparts using the project's test layout (see `docs/architecture/file-system.md` / `tech-stack.md`)
   - Add any tests explicitly named in the entity test cases and acceptance criteria
   - Run only those with the project's test runner

3. **Targeted integration tests (run only if the change crosses an integration seam):**
   - DB migration / schema change → corresponding integration tests and any test using the changed table
   - API endpoint change → integration tests for that route
   - Service contract change consumed by another service → tests for the consumer
   - If the change is purely intra-service or doc/comment-only, **skip integration tests entirely**

4. **Sanity unit-suite spot-check (only if changes are broad):**
   - For changes touching a shared module / interface used by many consumers, run the project's full unit suite once (using the runner documented in the **Quality Gate** section of `docs/architecture/tech-stack.md`, reconciled with the project's agent instructions (`CLAUDE.md`, `AGENTS.md`), `docs/architecture/coding-standards.md`, and `docs/architecture/test-gate.md` to run any additional mandatory suite commands and surface conflicts; or, when that section is missing or a placeholder, from those sources or the repository's documented build/task targets in that order)
   - For localized changes (single service / single API route / doc-only), skip this — the targeted run above is sufficient.

5. **Prompt-only bundle checks:**
   - For embedded prompt, skill, template, or documentation-only changes, use
     the shipped renderer to verify changed templates and includes resolve.
   - Verify newly documented local bundle or project-file references exist.
   - Treat policy wording as a manual specification-review concern. Do not
     require wording mutations, decision tables, or caller-path contracts
     unless the change modifies deterministic runtime behavior.

VALIDATE:
- Quality gates pass (stage-applicable pre-checks, format, and lint)
- All targeted tests pass (zero failures introduced by this change)
- Acceptance criteria from the applicable test plan or regression test expectations are exercised by the tests you ran (cite test names)
- Edge cases identified in the test plan are covered
- No regressions in the targeted scope

DO NOT RUN:
- Full integration suite (too slow for per-task QA; may have pre-existing failures)
- Red-team review (UAT owns red-team; running it here is redundant)

{{template "_review_output_policy" .}}

PRODUCE QA report at `{{.review_base}}qa-<timestamp>-{{.id}}.md`:
- If zero findings: compact PASS artifact only
  - Verdict: PASS
  - Scope reviewed: entity scope, touched paths, applicable context, and targeted test surface
  - Checks run: format/lint/tests summarized, not pasted
  - AC count reviewed
  - Duration if known
  - `0 defects found`
- If any failed command/test, missing AC proof, regression, pre-existing failure in scope, or non-blocking observation exists: full detailed report
  - Verdict: PASS or FAIL
  - Test scope rationale: which paths you ran and why (cite touched files from the Git scope)
  - Test results summary (counts, durations)
  - AC verification status — name the test that proves each AC
  - Edge cases tested
  - Any pre-existing failures encountered in the targeted scope (explicitly identified, not silently ignored)
{{end}}
{{define "_qa_process"}}{{template "_qa_process_body" .}}
DECISION:
- ALL PASS → end with `RECOMMENDED OUTCOME: pass`
- ANY FAIL → end with `RECOMMENDED OUTCOME: fail` and include the specific failures to fix in your final summary
- Do NOT run Shark status commands yourself; the parent loop will apply the outcome.
{{end}}
{{define "_qa_process_gate_result"}}{{template "_qa_process_body" .}}
DECISION:
- ALL PASS -> recommended_outcome: pass
- ANY FAIL -> recommended_outcome: fail. This outcome's role is `route_rework`
  — `gate_result.kickbacks` must stay empty; state the specific failures to
  fix in `gate_result.summary`.
- Do NOT run Shark status commands yourself; the parent loop will apply the outcome.

{{template "_gate_result_directive" .}}{{end}}
