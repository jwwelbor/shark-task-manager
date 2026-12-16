Review cross-feature integration for epic {{.id}}: "{{.title}}" before completion.

Check for existing report at {{.review_base}}{{.id}}-integration-review.md. If a report exists with a PASS verdict and the head commit it recorded still matches `git rev-parse HEAD`, advance immediately. If the prior report is FAIL or stale, run this review again.

---

FINAL INTEGRATION REVIEW

This gate reviews the epic's full accumulated diff across every feature and rework round. It is additive: it closes cross-feature interactions and defect-class sweeps that no single feature-scoped review can see on its own, and it never substitutes for a feature's own gate outcome.

RESOLVE THE REVIEW BASE:
(1) The epic's integration base is `{{.base_commit}}` (stamped when the epic first became active; stored in the epic's `context_data`).
(2) If that value is blank, this epic has no recorded base yet. Do not infer one from `git merge-base HEAD main` or any other guess (it is empty once child feature PRs have squash-merged into main). Report that an operator must run `shark context set {{.id}} --field base_commit --value <full-commit>`. This step carries no kickback, so the `gate_result`'s `no_kickback_reason` must state exactly why (no recorded integration base) — then recommend `blocked`.
(3) Otherwise review the epic's features with `shark list {{.id}} --json` and compute the full accumulated diff with `git diff {{.base_commit}}..HEAD` (use `git log --oneline {{.base_commit}}..HEAD` to attribute commits). Any unrelated interleaved trunk commit visible in that diff that isn't attributable to an in-scope feature still requires an explicit disposition in the report (tracked follow-up or accepted-as-unrelated) — never silently folded into a feature's reviewed diff.


READ:
(1) Epic PRD at {{.file_path}} for goals and scope
(2) All features: {{template "list_json" .}}, then for each feature read its file_path, current status, and — under its own review directory (the same `docs/plan/` -> `docs/review/` rewrite this epic's own {{.review_base}} was derived from, applied to that feature's file_path) — its code-review/qa/UAT reports for prior `gate_result` envelopes and any `remediation_sweeps`/`change_impacts` they carry
(3) {{.id}}-interaction-map.md's Interaction Contracts table for I-## rows; {{.id}}-cross-epic-map.md and docs/product/cross-epic-integration-map.md for X-## rows
(4) architecture.md in the epic directory, if present, for shape sources and ADR context
(5) Open `review-finding` notes across every feature in this epic, ADRs under docs/architecture/adr/ naming a changed path, project standards docs, and tech-debt entries (`shark list tech-debt`) naming a changed path

CLOSURE CHECKS:

## I-##/X-## interaction closure

For every I-## row in {{.id}}-interaction-map.md and every X-## row in the cross-epic maps whose producer OR consumer feature belongs to this epic: verify the row's own contract-test pointer resolves and its test passes, the live caller path exists in the current diff, and — for any `contract-only` staged edge — the counterpart identity, current status read live from Shark, shared-contract evidence, activation owner, and closure key are all present. A row whose producer and consumer are BOTH outside this epic is excluded entirely — never treated as closed, never reported at all. An unresolved pointer, a missing live caller path, or an incomplete staged-edge declaration is not-accounted; report it by row ID.

## I-03 defect-class sweep closure

For every E34-F06 `DefectClassSweep` referenced by an in-scope finding (from any feature's code-review/qa/approval report in this epic): verify `status: complete`. A sweep still `status: open` is not-closed — report its `class_key` and owning feature.

## Open findings, ADRs, standards, and predicted debt

Cross-check every open `review-finding` note, ADR, project-standards reference, and tech-debt (predicted-debt) entry naming a path present in the accumulated diff for an explicit disposition (fixed, dispositioned, or a linked follow-up key). An undispositioned reference naming a changed path is a finding.

GATE AUTHORITY (do not violate):

This review adds a gate; it never overrides or supersedes an existing feature verdict. A currently-rejected or currently-in-development feature blocks epic completion through its own status, not through this step.

If any in-scope feature does not currently hold a terminal, passing status, name that feature and its exact current status in the report as the reason epic completion remains blocked — even when every closure check above passes. Never report an overriding PASS that ignores it. This review does not introduce a global owner-approval requirement, and a `fail` outcome here reopens the epic to `active` without changing any individual feature's own status.

{{template "_review_output_policy" .}}

PRODUCE the integration review report to {{.review_base}}{{.id}}-integration-review.md as a `gate_result` object (I-02 GateResult v1; the entry shape for `remediation_sweeps` is defined in `skills/quality/workflows/defect-class-sweep.md`) nested inside the outer worker-control envelope — the outer envelope owns `recommended_outcome` and `evidence` only; `gate_result` carries everything below:
- `schema_version`, `summary`, `findings` (one per not-accounted/not-closed item above), `remediation_sweeps` (in-scope I-03 sweeps reviewed)
- `no_kickback_reason` — required whenever this gate carries no kickback and its outcome is `blocked`, `on_hold`, or `cancelled` (I-02 GateResult v1's own invariant); state the concrete reason (e.g. "no recorded integration base — see RESOLVE THE REVIEW BASE"). Omit on `pass`/`fail`.

Report body:
- If zero findings and every in-scope feature holds a terminal, passing status: compact PASS artifact only (verdict; scope reviewed — base/head commits, interaction rows/sweeps reviewed counts; `0 defects found`)
- Otherwise: full detailed report — interaction closure table (one row per in-scope I-##/X-##), sweep closure table, open-reference disposition table, and, if any in-scope feature is not terminal/passing, the explicit blocking-feature statement required above

REVIEW-FINDING LOG (structured, queryable — only when findings exist):
- One note per finding: {{template "create_note" .}} "<one-line finding summary>" --type=review-finding --created-by="<reviewer model>" --metadata='{"gate":"integration_review","severity":"<critical|high|medium|low>","closure_category":"<interaction|sweep|reference>","disposition":"open"}'

DECISION:
- Every I-##/X-## row and sweep accounted for, no undispositioned open reference, AND every in-scope feature terminal/passing -> recommended_outcome: pass
- Any not-accounted/not-closed item, undispositioned reference, or non-terminal in-scope feature -> recommended_outcome: fail. This outcome's role is `route_rework` — `gate_result.kickbacks` must stay empty; name the specific blocking rows/features in `gate_result.summary`. The parent loop returns the epic to `active` without altering any feature's own status.
- No recorded integration base (`{{.base_commit}}` blank; see RESOLVE THE REVIEW BASE above) -> recommended_outcome: blocked
- Do NOT run Shark status commands yourself; the parent loop applies the outcome and routes the epic.

{{template "_gate_result_directive" .}}
