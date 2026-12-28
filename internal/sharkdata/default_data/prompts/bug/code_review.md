{{template "_resume_preamble" .}}
{{template "advance_preamble" .}}

Review bug {{.id}} against its bug description, research report, and all unaccepted predecessor changes. Before advancing an in-flight bug, inspect existing evidence and return to the earliest step with missing or invalid evidence; preserve code and history. {{template "_bug_repair_contract" .}}

Review the working tree and history directly from Git (see READ step 4 below). A raw blocker must be refuted with evidence or downgraded with an evidence-based reason. If evidence refutes the blocking concern and leaves only a stylistic preference, preserve the original concern, evidence and report-only no-action disposition; do not run triage or write to Shark for that finding. A surviving substantive finding, including a substantive downgrade, follows normal triage through the host's procedure and permits only PASS-WITH-TRIAGE. An incomplete review cannot pass.

Use needs_research for a causal contradiction, fail for a coding defect, and blocked for unavailable external evidence. Retain every finding; route to the earliest invalidated stage. For route_rework outcomes leave kickbacks empty.

{{template "_code_review_process_body" .}}

For re-review, run the full-class re-verification procedure in
`skills/quality/workflows/defect-class-sweep.md` (if the bundle is not extracted, read it with `shark skill get quality workflows/defect-class-sweep.md`), enumerating its declared search scope for recurring defect classes while keeping general craft re-review scoped to the Round 2+ funnel delta in READ (4) plus prior open findings. Its evidence-based recurrence
classification and the project's retry limits govern escalation; do not treat
a raw review round count alone as recurrence. Preserve accepted dispositions
unless new evidence invalidates them.


The fail outcome's role is `route_rework`. Return pass only when all checks and complete current evidence pass; otherwise choose the earliest invalidated stage as above. The parent applies the outcome.

{{template "_gate_result_directive" .}}
