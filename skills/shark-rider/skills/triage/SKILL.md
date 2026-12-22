---
name: triage
description: Quick-capture and classify a work item discovered during development, routing it to the correct entity type (epic, feature, task, bug, tech-debt, change-card, idea, or note) under the right parent. Also records a requested change to work that is already tracked. Searches existing entities first to avoid duplication, proposes a classification, and confirms before creating. Use when you encounter work that needs to be recorded for later, the user says "/triage", or something should be tracked but its home is unclear. This is a capture-and-classify tool, NOT a create-and-elaborate tool.
---

# triage — Capture, Classify, and Route Work Items

You are performing **intake triage**: understand a discovered work item, find where it
belongs, propose a classification, and (after confirmation) create it with just enough
context. Then **stop** — no subtasks, no PRDs, no cascading workflow.

## Routing contract (for review and other finding-producer skills)

Any skill that surfaces a non-blocking finding — code review, deep-review, red-team,
UAT — must route it through this skill's decision tree: the fix-now gate (Step 0), the
existing-entity search (Step 3), and the classification table (Step 4). Tech-debt is only
one possible outcome of that classification; a finding may just as easily become a bug,
task, question, or change, or be resolved in place with no entity created at all. A
finding producer must never map severity straight to an entity type, and must not gate on
vague "fixed or triaged" language without naming this decision tree — that vagueness is
exactly what let a finding skip fix-now, dedup, and classification in the past.

### Host procedure for unattended review disposition

Use this branch when the parent explicitly dispatches a noninteractive review or says no respondent is available. In attended intake, present the Step 5 proposal once and wait for assent before writing. When mode is unknown and confirmation is needed, return the proposal to the parent. Silence, TTY state and a review verdict convey no authority.

1. Preserve the original candidate-bound packet, raw findings, validated decisions, evidence label, and requested and verified model attribution. Keep evidence-backed refutations with their reasons. For a finding downgraded to a stylistic Nit, retain the original concern and refuting evidence, then send the receiving parent an explicit report-only disposition bound to the finding, run, and candidate. State that no edit or tracker write is warranted and why. The parent must receive this record before accepting PASS-with-triage. Route a supported actionable downgrade through the remaining decision tree using its surviving fingerprint and retain its rationale. Incomplete evidence stops delivery. Keep unresolved blockers and accepted obligations with the active deliverable.
2. Check edit authority, stakes, proposed changed-line overlap, required verification and remaining budget before any edit. Use the tighter parent and project attempt limits. Subtract consumption once from totals and use explicit remaining allowances directly. Allow time for checks and required re-review. At the applicable repeat-rejection limit, send the parent both the current finding and prior attempted repair for the same defect class and behavior. Round number alone establishes no recurrence. Escalate unknown inputs.
3. **Fix** an unambiguous local repair within authorized scope and sufficient budget. Discretionary repairs must stay on already-changed lines or their directly covering tests. Public contract, security, persistence or cross-owner changes need separate scope authority. Overall diff size does not determine locality. For mandatory work that cannot be fixed, return the original candidate, fingerprint, constraint and needed repair to the parent. For each Fix, retain the actual diff, resulting candidate identity, focused check and required review and QA on that identity. Reclassify candidate size and risk at delivery re-review.
4. **Defer** only discretionary work with a concrete reason accepted behavior remains satisfied. Search the literal fingerprint first, then enumerate plausible types and parents on a miss (Step 3). Verify the open owner's scope. Associate a missing fingerprint with the existing owner once if authorized. Create only after both searches succeed without an owner. Use Step 4 classification and the Step 6 typed command. Never create an epic in this branch: return an epic-sized finding to the parent. Require explicit permission for the operation and target. For tasks, compare the requested feature key with the grant before invoking create. Read back project, assigned key, type, parent where applicable, outstanding scope and literal fingerprint independently before recording Defer. If a required tag has no fitting registered value, treat it as a missing permission.
5. The owning host serializes batch writes. Persist each fingerprint, mode, decision inputs, reason and receipt separately from reviewer evidence before processing the next. Reconcile a pending or ambiguous write with the tracker before retrying. Escalate if reconciliation fails. For a refusal or missing permission, send the parent the unresolved fingerprint, attempted or withheld operation, target feature or existing key, observed reason and action needed to obtain an authorized owner. A feature note alone leaves the finding pending.
6. Reconcile all actionable fingerprints before host success, CI or merge. Verify each Fix against its resulting candidate and each Defer against its readback and safe-deferral reason. Apply the owning project's review admission policy with the original evidence label. Host-only reconciliation uses the retained packet without another reviewer call. A read-only reviewer hands findings to the parent.

## Step 0: Fix-Now Gate

For unattended review disposition, use the **Fix** and **Defer** rules in the host procedure
above instead of this step.

Triage is for work that genuinely needs to be deferred. If the fix is trivial
(< ~20 lines, a typo/rename/null-check, a missing test, or it lives in a file already
edited in this branch) and it came from review/UAT of the current branch — **just fix it
now and stop**. Do not file an entity for work you can finish in place. When on the fence,
fix it. Otherwise proceed.

## Step 1: Understand

Identify **what** the work is, **where** it applies, and **why** it matters. If the
description is too vague to classify, ask exactly one clarifying question.

## Step 2: Quick Scope Assessment

Read the shared definitions, then decide the smallest durable home for the work:

```bash
shark skill get assessment references/scope.md
shark skill get assessment references/work-item-sizing.md
```

The scope reference defines epic, feature, task, and the other types. The sizing reference
defines `--size`. Do not restate or adjust either one. Triage adds two rules:

- **Note**: an observation, decision, question, or breadcrumb about one existing entity.
- **Size L or larger**: name the split policy's required action in the proposal. For XXL, offer the
  smaller items first.

For work that looks epic-sized:

- **One epic**: triage can create it. Name the person, action, and observable result that the
  scope reference asks for. If you cannot, classify it as an idea. When
  `docs/product/D01-vision-statement.md` and `docs/product/D02-success-criteria.md` exist, read
  them and name the outcome or success criterion that the epic serves, or say that it serves none.
- **Two or more epics**: do not create them here. Propose `/shark-rider breakdown <docs-path>` on
  the source document. If there is no document, propose one idea that records the request.

## Step 3: Search Existing Entities (dedup)

Before creating anything, search for existing coverage so you don't duplicate. If the
work item carries a `fingerprint` (a review/consolidator finding routed here as
`<relative_file_path>#<rule>#<slug>`), search for that exact string first —
`shark notes search "<fingerprint>"` for notes, `shark search "<fingerprint>"` for descriptions,
and a grep of `docs/plan/tech-debt/`, `docs/plan/bugs/`, etc. Run all three: notes search does
not read descriptions. A match means the same defect: use
the table below on the matched entity instead of creating a duplicate, and skip the broader
search. With no fingerprint (or no match), enumerate existing items of each candidate type,
not just a keyword search. Without `--all`, these lists can hide finished work:

- `shark progress` to understand current shape and active work.
- `shark list --all`, `shark list <epic> --all`, and `shark list <epic> <feature> --all` for
  likely epic/feature/task parents.
- `shark list bugs --all`, `shark list changes --all`, `shark list ideas --all`, and
  `shark list tech-debt --all` when those are candidate classifications.
- `shark notes search "<terms>"` for previous observations, blockers, decisions,
  and future-work breadcrumbs.

When an entity already covers the work, choose by what is being asked and by how that entity
stands:

- **Unfinished**: it is not in a terminal status.
- **Delivered**: it is in a terminal status because the work was done.
- **Declined**: it is in a terminal status without the work being done, such as cancelled,
  rejected, or won't-fix.

| | Unfinished | Delivered | Declined |
|---|---|---|---|
| **Observation**, no change asked | Note on it | Note on it | Note on it |
| **Change** to its scope or behavior | Requirement note on it | New item, linked to it | Cite the decision; create only if the user still wants it |
| **Defect** that it tracks or was meant to fix | Note on it | New item, linked to it: the defect came back | Cite the decision; create nothing without new evidence |

A defect that the entity does not track is not covered work, even when it was found while
building or reviewing that entity. Classify it in Step 4 and link it to the entity. In an
unattended run, return a declined match to the parent with the recorded decision. When a match
is an idea that was converted, follow it to the entity it became.

Triage never reopens an entity or changes its status. A requirement note does not rerun a step
that the entity has already passed, so name its current status in the proposal and say when the
change affects an earlier step. Never use an epic or feature in a terminal status as the parent
of new work.

When creating a new entity from a fingerprinted finding, include the fingerprint verbatim in its
description or as a note, so the next rerun's search actually finds it.

## Step 4: Classify

Combine the scope reference with the parents that Step 3 found:

| Work | Parent | Classification |
|------|--------|----------------|
| Epic-sized, one epic | None | **Epic** |
| Feature-sized | An unfinished epic fits | **Feature** under it |
| Feature-sized | No epic fits | **Idea** that names the closest epics |
| Task-sized | An unfinished feature fits | **Task** under it |
| Task-sized | No feature fits | **Bug**, **Tech Debt**, or **Change Card**, by the scope reference |
| Bug, tech debt, change card, or idea | Any or none | That type, linked to what it affects |
| Already tracked | That entity | The row from the Step 3 table |

Tie-breakers: prefer **task** over feature (cheaper to promote than demote); **bug** when
behavior is wrong, **tech-debt** when behavior is correct but the code is hard to maintain;
**idea** while still exploratory.

## Step 5: Propose (Interactive - wait for confirmation)

```
## Triage Proposal
**Description**: <your understanding>
**Scope assessment**: <note | task | feature | epic | standalone> — size <label, or none for a note>, <why>
**Classification**: <Epic | Feature | Task | Bug | Tech Debt | Change Card | Idea | Note | Requirement note>
**Parent/Location**: <parent key + title, or N/A for standalone>
**Rationale**: <1–2 sentences>
**Existing coverage**: <none, or entity key + title + status + what happens to it: note, requirement note, or link>
**Demoable result**: <epics only: person, action, observable result, and the product outcome it serves>
**Tag**: <only when required: registered tag, or "none fits" and the question which to use>
**Proposed title**: <concise title>
Create this? (or suggest changes)
```

Do not propose an identifier for the new item. Shark assigns it when the create
command succeeds. **Do not create until the user confirms.**

## Step 6: Create

Create the entity of the appropriate type with the minimum required fields,
using Shark-native commands only.

Pass `--size=<label>` on every create except a note. Before the first create, read
`tag_required_for` in `.sharkconfig.json`. If it lists the type, add `--tag=<name>` with a
registered name from `shark tags list`. If none fits, ask the user. Do not register a new tag
yourself.

- **Epic** (attended only):
  `shark create epic "<title>" --size=<label> --description="<person, action, observable result>"`
- **Bug**:
  `shark create bug "<title>" --size=<label> --severity=<critical|high|medium|low> --description="<breadcrumb>"`
  plus `--linked-type=<epic|feature|task> --linked-key=<key>` when there is a known parent.
- **Tech Debt**:
  `shark create tech-debt "<title>" --size=<label> --category=<code-quality|architecture|dependency|testing|performance|documentation> --severity=<critical|high|medium|low> --description="<breadcrumb>"`
- **Task**:
  `shark create task <epic-key> <feature-key> "<title>" --size=<label>`.
- **Feature**:
  `shark create feature <epic-key> "<title>" --size=<label>`.
- **Change Card**:
  `shark create change "<title>" --size=<label> --justification="<why>" --description="<breadcrumb>"`
  plus `--epic=<key>` or `--feature=<key>` when a known anchor is unfinished. For a finished one,
  use the link below.
- **Idea**:
  `shark create idea "<title>" --size=<label> --description="<breadcrumb>"`.
- **Note**:
  `shark create note <target-key> "<breadcrumb>" --type=<comment|blocker|question|future|reference>`.
- **Requirement note** (a change to an unfinished entity):
  `shark create note <target-key> "<the change, in the user's words>" --type=requirement`.
- **Link to the existing entity**, after creating the new item:
  `shark link <new-key> <existing-key> --type=follows` for changed scope, or
  `--type=spawned_from` for a defect. An idea cannot be on either side of a link: name the
  other key in the new item's description instead.

The created description or note should be a **breadcrumb, not a spec**: enough
context to recover what was found, where it was seen, why it matters, and any
obvious parent/link. Do not write acceptance criteria, implementation plans, PRDs,
or child task breakdowns during triage.

After creating, link or anchor the entity to whatever made it relevant (the
parent epic/feature/task) so it does not float unanchored in the backlog. Capture
the assigned key from the create response. If the created entity has a
generated placeholder file, update it with the investigation context already
available: what was observed, where it was found, why it matters, and any
concrete breadcrumbs or links discovered during triage. Do not leave the
placeholder empty, but do not turn this into a full research or specification
task either; fill it with the information you already have. For an epic, put the demoable
result under a `## Demoable result` heading, which epic refinement keeps. Then **stop**.

## Anti-patterns

- Creating an entity for a trivial fix that should be handled immediately.
- Creating before the user confirms the proposal.
- Creating an epic without a demoable result, or creating several epics.
- Reopening finished work, or searching without `--all` and missing it.
- Filing a declined item again without new evidence.
- Deduplicating only by keyword search instead of enumerating each candidate entity type.
- Proposing or reserving entity identifiers before Shark creates them.
- Writing a full spec, plan, task tree, or design document during triage.
- Creating an unanchored backlog item when a parent or note target is known.
- Treating vague input as classified work instead of asking one clarifying question.
