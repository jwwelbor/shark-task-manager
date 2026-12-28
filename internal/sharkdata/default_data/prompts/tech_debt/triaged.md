{{template "_resume_preamble" .}}
{{template "advance_preamble" .}}

{{template "_durable_sources" .}}

Resolve tech debt {{.id}}: "{{.title}}".

Category: {{.category}} | Severity: {{.severity}}

REOPENED OR REWORK DISPATCH: before you change any code, read the latest transition note and the gate report that note cites, and the work item's decision notes. Also read every `review-finding` note and every `review` note (including a `no_kickback_reason` note) with `shark td notes {{.id}} --json`, which shows the `disposition` metadata; read them all, however many. Treat `open` and `severity_conflict` as unresolved: fix each finding or record a cited reason it does not apply. Findings marked `fixed`, `already_dispositioned`, or `not_reproducible` are already dispositioned.

RESOLVE THE QUALITY GATE (before you implement):
The project defines its quality gate locally, in the **Quality Gate** section of `docs/architecture/tech-stack.md`. Run every command that section requires at this stage, including pre-checks, in the order it lists them, and follow any rules it points to. Also check the project's agent instructions (`CLAUDE.md`, `AGENTS.md`), `docs/architecture/coding-standards.md`, and `docs/architecture/test-gate.md`: run any additional mandatory gate commands they require and surface any conflict between them rather than silently dropping a command. When that **Quality Gate** section is missing or a placeholder, determine the commands from `CLAUDE.md`, `AGENTS.md`, `docs/architecture/coding-standards.md`, `docs/architecture/test-gate.md`, or the repository's documented build/task targets, checking the sources in that order. If a required command fails or cannot run, preserve its bounded diagnostic output and fail the gate immediately; do not start a later, broader command or any review dispatch. If every source is absent or contains only a placeholder (for example "To be defined" or an unfilled template field), recommend `blocked`, put a recommendation to run project bootstrap in `gate_result.no_kickback_reason`, and do not implement. Missing quality limits never block.

Check for existing resolution: review recent git changes. If resolution exists, read the sources in READ, then advance immediately only when the resolved quality gate passes, the self-review in the Craft Rubric below is recorded with no unresolved finding against that existing diff, and every EXIT GATE item is met.

Otherwise, continue with resolution per the plan below.

---

TECH DEBT RESOLUTION

PRECEDENCE: for existing or resumed code, preserve the code and history, and prove behavior-changing code with tests that fail without it instead of deleting it. Refactors and prompt, documentation or configuration changes follow the verification table in the TDD process below.

READ:
(1) Tech debt description at {{.file_path}}
(2) Local standards, each one that exists:
    - `CLAUDE.md` and `AGENTS.md`
    - `docs/architecture/coding-standards.md` and the standards sub-files it links, including the Quality Limits (with Limit exceptions) and Testing Standards sections
    - `docs/architecture/patterns-catalog.md`
    - the Quality Gate section of `docs/architecture/tech-stack.md`
(3) Related code areas (grep for affected components)

IMPLEMENT:

Step 1 — ANALYZE:
- Understand the scope and impact of the tech debt
- Identify affected files and components

Step 2 — RESOLVE:
{{template "_tdd_process" .}}
- Implement the resolution following existing patterns and the local standards
- Ensure no regressions are introduced
Resolve each limit as the Craft Rubric below directs, and write within the resolved limits on the first pass. Its edited-code rule covers every code file you edit: each ends within every resolved limit, including overages that predate your change, and each is measured in full, not only the changed lines. When the project declares a measuring command, run it so it covers every edited code file in full; when that command measures only new code, measure the rest of each edited file by tool or by hand.
If you doubt that a refactor this rule requires is safe, consult the architect: do not leave the overage in place, and do not record a limit exception yourself. Recommend `blocked` and name the file, the unit, the limit and its source label, the measured value, the refactor you considered and the safety concern in `gate_result.no_kickback_reason`.

Step 3 — QUALITY GATE (MANDATORY):
Run the resolved quality gate commands before advancing. Fix ALL failures before advancing. No exceptions.
A failure that predates your change and sits outside the files you changed: fix it when the fix is straightforward and within scope; otherwise route it as a bug through the triage skill. Either way, while the gate fails it is unmet: recommend `fail`. A limit overage inside a file you edited is not this case: the edited-code rule governs it.

Step 4 — SELF-REVIEW (before exit):
Run the self-review checklist in the Craft Rubric below against your own diff. Fix every finding, or record a cited reason why the item is not applicable. Re-run the quality gate after any fix.

EXIT GATE:
- Tech debt is resolved
- Quality gate passes
- No unrelated changes
- Evidence walk: outer `evidence[]` names the test or check for each AC ID
- Every code file you edited is within the resolved limits (file length and every function in it, including overages that predate the change), measured in full, with each limit's source label stated in `evidence[]`; any unit still over a limit names the limit exception that covers it
- Self-review is recorded with no unresolved finding, as an `evidence[]` entry

## Reference Methodology

{{include: skills/quality/context/craft-rubric.md}}

SUMMARY LINE: Begin `gate_result.summary` with the line `ACs verified: <ids>; red-first: <n>/<m>; commit: <sha>`. Write `none` when there are no AC IDs, `0/0` when no TC changes behavior, and `none` when there is no commit.
Put the per-AC evidence walk, the limit source labels and the self-review record in outer `evidence[]` entries: one entry per AC ID or record, each with `kind`, `pointer` (the test, check or file) and `summary`. `gate_result.summary` holds only the summary line and the verdict, including any blockers DECISION requires there, within its 1000-byte cap.

DECISION:
- Exit gate met -> recommended_outcome: pass
- Cannot resolve (external blocker) -> recommended_outcome: blocked; state
  the blocker in `gate_result.no_kickback_reason` (this is a single-entity
  item — there is nothing else to kick back)
- Determined not worth fixing -> recommended_outcome: wont_fix; state why in
  `gate_result.no_kickback_reason`
- Otherwise unresolved -> recommended_outcome: fail. This outcome's role is
  `route_rework` — `gate_result.kickbacks` must stay empty; state the
  specific blockers in `gate_result.summary`.

{{template "_gate_result_directive" .}}
