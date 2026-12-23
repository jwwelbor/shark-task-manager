{{template "_resume_preamble" .}}Assess epic {{.id}}: "{{.title}}".

Check epic metadata: {{template "get_json" .}}. If already reclassified (status is cancelled or on_hold with a reclassification note), route immediately.

---

EPIC INTAKE TRIAGE — confirm this is genuinely epic-scale work before the heavyweight refinement/research/design/decomposition pipeline runs. A misfiled epic (e.g. docs-only work with no runtime code) can never legitimately decompose into features; catching it here avoids a downstream decomposition step inventing filler features just to satisfy the "at least one feature" gate.

READ:
(1) Epic description at {{.file_path}}
(2) Codebase via quick grep for related files, runtime code, and existing entities that might already cover this work

{{template "_product_critical_path_guard" .}}

## Step 1: Classification Validation

Is this genuinely an EPIC?

{{include: skills/assessment/references/scope.md}}

Apply the scope reference above. An epic fails this check when it does not meet the epic row, when nobody can see its result working, or when its result is only visible after a later epic ships.

If it is an epic, skip to Step 3.

If only the demoable result is missing but the work is otherwise epic-sized, do not refile it: name the missing person, action, or result in your final response and end with `RECOMMENDED OUTCOME: blocked`.

## Step 2: Reclassify If Misfiled

Choose the target type from the table in the scope reference above.

An epic has no natural existing container, so **Feature** and **Task** targets need a container chosen first:

- **Feature**: choose a clearly related, non-cancelled parent epic for this capability: `shark list`. If no safe parent exists, explain why in your final response, end with `RECOMMENDED OUTCOME: blocked`, and STOP — do NOT create the feature under the epic being cancelled.
- **Task**: choose a parent epic, then find or create an enhancement feature under that parent: `shark list <parent-epic>` | grep -i enhance. If no safe parent exists, explain why in your final response, end with `RECOMMENDED OUTCOME: blocked`, and STOP — do NOT create the task under the epic being cancelled.

Once the target type (and container, for Feature/Task) is determined:

{{include: skills/assessment/workflows/reclassify-misfiled-entity.md}}

## Step 3: Route

Genuine epic -> end with `RECOMMENDED OUTCOME: pass`

Do NOT run Shark status commands yourself; the parent loop will apply the outcome.

{{template "_outcome_line_directive" .}}
