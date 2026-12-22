{{template "_resume_preamble" .}}Assess feature {{.id}}: "{{.title}}".

This step checks scope only: is it the right type of work item, and is it small enough to continue? Research decides the complexity tier. Do not choose one here.

READ:
(1) Feature description at {{.file_path}} and its metadata: {{template "get_json" .}}
(2) Parent epic PRD for context ({{template "get_json_epic" .}} for path)
(3) Codebase via quick grep for related files and patterns

{{include: skills/assessment/references/scope.md}}

{{template "_sizing_scale" .}}

## Step 1: Is it a feature?

Apply the scope reference above. If it is a feature, go to Step 2.

If it is really a task, it already has a natural container: find or create an enhancement feature under its own parent epic with {{template "list_epic" .}} | grep -i enhance. If it is another type, use the table in the scope reference. Then refile it:

{{include: skills/assessment/workflows/reclassify-misfiled-entity.md}}

STOP once reclassified.

## Step 2: Is it small enough?

Use the recorded size. If the feature is unsized, judge it against the scale above and state the size in your final response.

- L, XL, or 9 or more likely tasks: add a `## Split review` section to {{.file_path}} with your recommended split, or the reason the feature stays whole. Then continue. Do not change feature boundaries yourself.
- XXL: add the same section with the proposed split, then stop and end with `RECOMMENDED OUTCOME: blocked`. The owner must agree a split or a smaller scope before research starts.

## Step 3: Route

End with `RECOMMENDED OUTCOME: pass` to enter research, unless Step 2 blocked the feature. Do NOT run Shark status commands yourself; the parent loop will apply the outcome.

{{template "_outcome_line_directive" .}}
