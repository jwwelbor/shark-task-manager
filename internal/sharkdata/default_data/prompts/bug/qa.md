{{template "_resume_preamble" .}}
{{template "advance_preamble" .}}

Verify bug {{.id}} against its bug description, research report, and reviewed candidate. Execute production-caller scenarios and boundary and preservation assertions; source review alone is insufficient. Confirm candidate evidence is current. Before advancing an in-flight bug, inspect existing evidence and return to the earliest step with missing or invalid evidence; preserve code and history. {{template "_bug_repair_contract" .}}

Use review_code when current code-review evidence is missing or stale but the implementation remains valid; use needs_research for causal contradictions, fail for implementation defects, and blocked for unavailable external evidence. Retain every finding and route to the earliest invalidated stage. For route_rework outcomes leave kickbacks empty.

{{template "_qa_process_body" .}}

The fail outcome's role is `route_rework`. Return pass only when all checks and complete current evidence pass; otherwise choose the earliest invalidated stage as above. The parent applies the outcome.

{{template "_gate_result_directive" .}}
