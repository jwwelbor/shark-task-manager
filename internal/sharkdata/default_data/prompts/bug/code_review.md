{{template "_resume_preamble" .}}
{{template "advance_preamble" .}}

Review bug {{.id}} against the accepted repair plan, research, coverage index and all unaccepted predecessor changes. Bind review evidence to the complete candidate and plan revision. Before advancing an in-flight bug, inspect existing evidence and return to the earliest step with missing or invalid evidence; preserve code and history. Verify the parent-supplied approved snapshot and digest; a clean older checkout may retain an earlier plan, while a new material plan change requires review. Review the plan's single coverage index, which maps each obligation to its authoritative source, production caller or boundary, planned change, required assertions, and links to a separate mutable evidence record. Do not change the plan while reviewing its revision. {{template "_bug_repair_contract" .}}

For a structured pass, choose a new report path inside the Shark project, such as a unique directory under `.shark/runs/`, and retain the scope sidecar produced by the deep-review report writer there. Include exactly one outer evidence entry with `kind: bug_review_scope`, its project-relative `pointer`, and `summary: sha256:<hex digest>` of those exact retained scope bytes. The parent checks the report's scope digest and current source candidate before advancing. Keep the same scope artifact for QA.

Capture against the independently approved `bug_review_baseline` commit. Set `REVIEW_PLAN_SHA256` to the approved plan digest without its `sha256:` prefix; ensure the scope, every angle result, and the report carry that exact plan revision.

When the parent supplies a capture and preview, validate the captured scope and preview with `adaptive_review.py validate-scope --preview-file "$REVIEW_PARENT_PREVIEW_PATH"` before dispatch, using the parent-supplied scope and roots. Pass the validated per-angle assignments to reviewers. If the preview is invalid, review the full manifest fresh; invalid capture evidence stops the review. Record each angle's actual inspections and its own `cross_file_fresh` declaration. For a host-dispatched review with validated assignments, pass the verified preview to the report writer with `--carry-plan`.

For a six-angle bug review, use review packet version 3 for all angle packets and consolidated decisions. Every finding must include `related_files`: provide `[]` only when the finding is known to affect its primary file alone, or list each additional affected repository-relative path once. Preserve the same scope when consolidating. If the scope is unknown, retain the finding and identify the uncertainty; do not assert an empty impact set. Credit version 2 is a separate carried-unit contract.

On a six-angle review, link every `gate_result.findings[]` entry to the decisions it reports: set `review_finding_ids` to their `finding_id` values from `bug_review_decisions`. Name only decisions that are not refuted, and name each decision in at most one `gate_result` finding. Omit `review_finding_ids` for a repository-wide finding that no decision scopes. A missing, repeated, unknown or refuted link makes the next review inspect every file again.

Also retain the generated deep-review report and include a digest-bound `bug_review_report` evidence reference in the same format. Include the generated candidate-bound decisions JSON as a digest-bound `bug_review_decisions` reference. For a native or dispatched six-angle review, retain the actual six angle-results JSON and include a digest-bound `bug_review_angles` reference. A comparable alternate-model CLI review uses its report and decisions without angle results. Its decisions must declare every changed path actually inspected; the writer and QA verifier reject any omission from the frozen manifest. A raw blocker must be refuted with evidence or downgraded with an evidence-based reason. If evidence refutes the blocking concern and leaves only a stylistic preference, preserve the original concern, evidence and report-only no-action disposition; do not run triage or write to Shark for that finding. A surviving substantive finding, including a substantive downgrade, follows normal triage through the host's procedure and permits only PASS-WITH-TRIAGE. An incomplete review cannot pass.

When a reviewed material decision affects specifications or acceptance criteria, add exactly one `MATERIAL_DECISION: <decision-id>` line to the report body and retain two additional candidate-bound JSON files: `bug_review_material_impacts` lists each marked decision's source pointer/digest and the complete expected artifact and caller/criterion sets; `bug_review_material_dispositions` records one evidence-backed disposition for every listed member. Bind both files with SHA-256 header fields in the report and outer evidence references. A decision source in the frozen tree declares its obligations with `MATERIAL_DECISION_SOURCE: <decision-id>`, `MATERIAL_AFFECTS_ARTIFACT: <path>` and `MATERIAL_AFFECTS_CRITERION: <entity> <caller> <criterion>` lines; the parent enumerates those lines independently and requires the expected sets and dispositions to match them, whether or not the report carries a marker. The parent compares expected sets and dispositions at code-review and QA admission; never put these records in GateResult `change_impacts`, which remains planning-gate-only. For a finding downgraded to report-only Nit, do not create this receipt yourself: the parent observes and supplies a separate run-scoped `bug_parent_triage_observation` after the host has confirmed the original concern, refuting evidence, zero edits and zero tracker writes.
Use review_plan for a valid plan whose approval is missing or stale; use needs_research for a causal contradiction, replan for a design omission, fail for a coding defect, and blocked for unavailable external evidence. Retain every finding; route to the earliest invalidated stage. For route_rework outcomes leave kickbacks empty.

{{template "_code_review_process_body" .}}

For re-review, run the full-class re-verification procedure in
`skills/quality/workflows/defect-class-sweep.md` (if the bundle is not extracted, read it with `shark skill get quality workflows/defect-class-sweep.md`). Its evidence-based recurrence
classification and the project's retry limits govern escalation; do not treat
a raw review round count alone as recurrence. Preserve accepted dispositions
unless new evidence invalidates them.


The fail outcome's role is `route_rework`. Return pass only when all checks and complete current evidence pass; otherwise choose the earliest invalidated stage as above. The parent applies the outcome.

{{template "_gate_result_directive" .}}

REQUIRED OUTER EVIDENCE for a success outcome of this step (this replaces the empty array shown above; replace every `<...>` placeholder, and copy parent-supplied approved entries exactly):

```
  "evidence": [
    {"kind": "bug_repair_plan", "pointer": "<project-relative plan file>", "summary": "sha256:<hex digest of the plan>"},
    {"kind": "bug_review_baseline", "pointer": "<full commit hash of the plan's review baseline>"},
    {"kind": "bug_review_scope", "pointer": "<project-relative scope sidecar>", "summary": "sha256:<hex digest of its bytes>"},
    {"kind": "bug_review_report", "pointer": "<project-relative deep-review report>", "summary": "sha256:<hex digest of its bytes>"},
    {"kind": "bug_review_decisions", "pointer": "<project-relative decisions JSON>", "summary": "sha256:<hex digest of its bytes>"},
    {"kind": "bug_review_angles", "pointer": "<project-relative angle results; six-angle reviews only>", "summary": "sha256:<hex digest of its bytes>"}
  ]
```
