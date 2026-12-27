{{template "_resume_preamble" .}}
{{template "advance_preamble" .}}

{{template "_durable_sources" .}}

Write epic PRD for {{.id}}: "{{.title}}".

Check for existing PRD at {{.file_path}}. If PRD exists with all required sections populated, advance immediately unless the re-entry check below says otherwise.

{{template "_reentry_check" .}}

---

{{include: skills/specification-writing/workflows/write-epic.md}}

READ:
(1) Epic description at {{.file_path}}
(2) Every document listed under `## Sources` in the epic file, when that section exists
(3) Codebase: CLAUDE.md for project context and conventions
(4) docs/product/direction.md if present: follow the client and council rulings that apply. If this epic conflicts with one, raise a Question for the council; do not decide the matter again

PRODUCE epic PRD with these sections (and ONLY these — this is the single source of business context):
(1) Problem statement and business justification
(2) Goals and success criteria (measurable)
(3) Scope: in-scope and out-of-scope boundaries
(4) Constraints and assumptions
(5) Stakeholder impact
(6) High-level acceptance criteria (UAT scenarios)

If the epic file already has `## Demoable result` or `## Sources`, keep both sections. The demoable result must appear as one of the UAT scenarios.

CRITICAL: This PRD is the source of truth for business context. Features will REFERENCE this document — they must not restate its content.

## Durable unresolved decisions

For each material unresolved decision, use
`skills/question-management/SKILL.md` to create or reuse a linked Q###. Record
a non-material rationale in the PRD; do not treat the absence of `TBD` text as
decision closure.

EXIT GATE:
- All 6 sections populated with specific, measurable content
- No TBDs, no vague language
- Success criteria are testable
- Scope boundaries are clear

{{template "_outcome_line_directive" .}}
