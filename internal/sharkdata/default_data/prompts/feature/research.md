{{template "_resume_preamble" .}}
{{template "advance_preamble" .}}

Research feature {{.id}}: "{{.title}}" using the v2 universal recipe catalog.
Read it with `shark data get research/recipes.yaml`; the command reads the
configured catalog or its embedded default without installing shark-data.
Read the parent report, parent PRD, siblings, {{.file_path}}, and only the
category-specific sources selected by the report checklist.

Write only `research-report.md` beside the feature file and register that
report as a related document on {{.id}}. Its front matter must include only
`research_schema: 2`, `rigor`, a `categories` list drawn only from the
recipe's category vocabulary (e.g. `frontend`, `backend`, `api`, `data`,
`workflow_operations`, `documentation` — never a module ID), and a boolean
`related_work` front matter field (`true` or `false`, not a list — distinct
from the `related_work` checklist module below). Do not include `entity_key`,
`entity_type`, or `recipe` — shark already knows the entity and there is only
one recipe.

Include Scope, Research checklist, Capability map, Findings, Decisions, and
Sources. The checked checklist is both the research plan and completion
record: every selected catalog module needs a concrete `Evidence:` path. Each
entry must be a single markdown checkbox line, never a heading, in this exact
form: `- [x]` followed by the module id in backticks, then
`— Evidence: <path>` (e.g. `- [x] scope_vocabulary — Evidence: path/to/file`).
Always select `scope_vocabulary`, `affected_implementation_or_contract`, and
`related_work`; standard adds `pattern_contract` or `dependency_impact`; and
complex also adds `cross_boundary_risks` and `alternatives`.

The Capability map must decide REUSE, EXTEND, NEW, or CONTRADICTS for relevant
parent, sibling, and related capabilities. Cite upstream reports rather than
copying them, and record whether this feature extends or creates a capability.

## Decide the complexity tier

You decide the tier for this feature. Set `rigor` in the front matter to it in
lowercase, and state the deciding signal and its source under Decisions. Shark
stores the tier when the feature leaves research, and every later step uses it.

{{include: skills/assessment/references/complexity-tiers.md}}

If the report already has a `## Tier escalation` section, a later step found
something this research missed. Settle that reason first: correct `rigor`, add
the checklist evidence the new tier needs, move the reason into Decisions, and
remove the section.

The artifacts and gates each tier requires are in
`skills/quality/context/tier-matrix.md`. Do not restate them.

Route from the tier. Shark rejects an outcome that leads to
another tier's next step. SIMPLE ends `RECOMMENDED OUTCOME: simple`; STANDARD ends
`RECOMMENDED OUTCOME: standard`; COMPLEX ends `RECOMMENDED OUTCOME: pass`.

{{template "_outcome_line_directive" .}}
