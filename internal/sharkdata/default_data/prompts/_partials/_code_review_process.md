{{define "_code_review_process_body"}}Run the host-installed `shark-rider/skills/deep-review/SKILL.md` multi-agent procedure for this code-review gate, including its capability ladder and consolidation. The parent retains the entity lease and transitions; reviewers supply evidence only.

{{include: skills/quality/workflows/review-code.md}}

READ:
(1) Entity specification at {{.file_path}} for acceptance criteria
(2) Applicable feature spec or bug research report for architecture decisions and requirements
(3) Applicable test plan or regression test expectations for expected assertions
(4) The complete review scope. On Round 1, inspect `git status --short`, `git diff HEAD` (working tree, staged and unstaged) and `git diff <merge-base>..HEAD` (the merge base is the accepted baseline named in the plan or specification, otherwise the base branch), plus relevant untracked files. On Round 2+ re-reviews when a prior complete automated review report on the same merge base (regardless of prior verdict) records a `candidate_commit` from a clean committed tree that is a reachable ancestor of `HEAD` (otherwise fall back to Round-1 scope), narrow the diff to `<prev_candidate_commit>..HEAD` plus working tree (`git diff HEAD`) and re-verify prior findings (reviewing direct callers only when a modified symbol/contract affects them) while carrying forward unchanged files and unchanged sections of modified files (reviewing only the changes since `<prev_candidate_commit>` unless a modified symbol/contract directly breaks another site). Uncommitted worker edits in an in-place checkout are always in scope; hand every reviewer the same command output, base/candidate commits and changed-file list.
(5) CLAUDE.md for coding standards

REVIEW:
- [ ] Changes match entity scope (no unrelated modifications)
- [ ] Code follows CLAUDE.md patterns (service layer, error handling, etc.)
- [ ] Architecture aligns with accepted decisions
- [ ] No hardcoded values that should be configurable
- [ ] Error handling follows project conventions
- [ ] No security vulnerabilities (injection, XSS, etc.)
- [ ] Acceptance criteria from the entity specification verified against implementation
- [ ] TDD compliance — tests from the applicable test plan or regression test expectations are implemented and passing

PROMPT-ONLY SCOPE:
- For embedded prompt, skill, template, or documentation-only changes, verify
  rendering, include resolution, golden updates, and newly documented file
  references.
- Review policy wording against the specification. Do not require wording
  mutation tests, decision tables, or caller-path contracts unless the change
  modifies deterministic runtime behavior.

{{template "_review_output_policy" .}}

PRODUCE code review report at `{{.review_base}}code-review-<timestamp>-{{.id}}.md`.
Include the actual deep-review report, the merge-base commit, the candidate commit (`git rev-parse HEAD`) and the changed-file
list so later gates can follow the evidence; keep earlier reports.
- If zero findings: compact PASS artifact only
  - Verdict: PASS
  - Scope reviewed: task spec, feature context, diff, and implementation surface
  - Checks run: review checklist and tests/commands referenced, summarized
  - AC count reviewed
  - Duration if known
  - `0 defects found`
- If any blocker or non-blocking observation exists: full detailed report
  - Verdict: PASS or FAIL
  - Findings with file paths, evidence, failed commands/tests if any, affected ACs, and concrete fix guidance
  - AC verification status
{{end}}
{{define "_code_review_process"}}{{template "_code_review_process_body" .}}
DECISION:
- ALL PASS → end with `RECOMMENDED OUTCOME: pass`
- ANY FAIL → end with `RECOMMENDED OUTCOME: fail` and include the specific findings to fix in your final summary
  (Check report at {{.review_base}} on resume)
- Do NOT run Shark status commands yourself; the parent loop will apply the outcome.
{{end}}
{{define "_code_review_process_gate_result"}}{{template "_code_review_process_body" .}}
DECISION:
- ALL PASS -> recommended_outcome: pass
- ANY FAIL -> recommended_outcome: fail. This outcome's role is `route_rework`
  — `gate_result.kickbacks` must stay empty; state the specific findings to
  fix in `gate_result.summary`. (Check report at {{.review_base}} on resume)
- Do NOT run Shark status commands yourself; the parent loop will apply the outcome.

{{template "_gate_result_directive" .}}{{end}}
