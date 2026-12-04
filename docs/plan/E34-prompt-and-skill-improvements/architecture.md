---
type: architecture
epic: E34
last_updated: 2026-08-30
---

# E34 Workflow Quality Architecture

## Purpose

This architecture defines the shared contracts introduced by E34-F05 through
E34-F10. It keeps workflow policy in reusable bundle content, lifecycle
authority in the parent orchestrator, project commands in each project, and
durable evidence in existing Shark records.

## Design principles

1. **Parent owns state.** A dispatched worker returns bounded evidence. The
   parent binds it to the active entity and lease, persists it, applies
   validated kickbacks, advances by the configured outcome, and releases.
2. **Validate before object access or mutation.** Model output is untrusted.
   Decode the top-level shape, version, fields, bounds, and workflow outcome
   before any persistence call.
3. **One producer contract, many consumers.** Prompts and skills reference the
   shapes here instead of copying field lists.
4. **Evidence before escalation.** Defect recurrence and decision impact come
   from completed scopes and durable records, not round counts.
5. **Canonical policy, local commands.** Shark defines evidence requirements;
   a project defines the executable commands, environment, standards, and
   model choices that satisfy them.
6. **No silent authority changes.** Final integration review adds assurance but
   never rewrites an independent feature verdict.

## Architecture decisions

| ID | Decision | Rationale | Consequence |
|---|---|---|---|
| ADR-E34-01 | Use one canonical worker-control envelope, with a versioned `GateResult` nested for gate steps, and parent-owned persistence. | Existing Rider and core-runner result grammars diverge, while workers cannot safely mutate lifecycle state. | Both paths validate the same bounded outer envelope and nested contract before a configured transition; non-gate steps retain their compatible outcome path during migration. |
| ADR-E34-02 | Reuse typed notes, workflows, Questions, councils, and I/X maps rather than add review, recurrence, or decision tables. | The existing records already provide durable ownership, links, and lifecycle controls. A new store would duplicate authority without solving the worker-to-parent boundary. | Persistence metadata and references must remain bounded and idempotent; analytics can be designed later from adoption evidence. |
| ADR-E34-03 | Define canonical evidence policy but leave commands, standards, environments, and model choices to each project. | Shark ships reusable content to heterogeneous projects and must not require a language, runner, database, or provider. | Canonical gates require executable evidence fields; project guidance supplies the exact command and working directory. |
| ADR-E34-04 | Add `integration_review` as an additive epic gate with non-supersession authority. | Feature-scoped gates can miss accumulated-diff defects, but a later pass must not erase a failed required verdict. | Final review verifies I-##/X-## closure, impacts, guards, and standards while preserving configured feature-gate outcomes. |
| ADR-E34-05 | Classify replace-only overrides by digest and require explicit acknowledgement for a new baseline. | Automatic merges or baseline advances could silently hide canonical policy or alter project-owned files. | Status and dry-run are content-private and non-destructive; reconciliation remains an operator action. |

All material E34 architecture choices above are settled by the PRD, research,
and feature packets. No unresolved decision meets the Question materiality
threshold, so this design creates no Q### record.

## Component boundaries

| Component | Owns | Does not own |
|---|---|---|
| Gate worker | Gate analysis and one bounded result | Claims, status mutation, note persistence, release |
| Worker-control/GateResult parser | Canonical final-envelope selection, nested GateResult decoding, schema validation | Entity lookup or writes |
| Parent result coordinator | Entity/run/session binding, replay state, persistence order, kickbacks | Gate reasoning or workflow outcome definitions |
| Workflow service | Valid outcomes and target status resolution | Interpreting gate prose |
| Note and entity services | Durable typed notes and validated status operations | Reading unvalidated model output |
| Embedded quality content | General tier, sweep, planning, and review policy | Project-specific commands or standards |
| Project guidance | Exact validation commands, environment, standards, local policy | Canonical Shark semantics |
| Override drift service | Digests, baselines, classifications | Override content merge, deletion, or rewrite |
| Product critical-path guard | Reads D01, D02, roadmap, and the durable critical-path artifact before selection or dispatch; records path-gate and side-quest disposition | Lifecycle propagation (E34-F07) or quality-gate evaluation (E34-F08) |

## Gate result flow

1. The parent reads the live entity, current route step, its `result_contract`,
   configured outcomes and their semantic roles, durable `run_id`, active lease
   session, and worker retirement state.
2. The worker returns the existing single worker-control envelope with
   `kind: final`. It carries the opaque `recommended_outcome`, bounded common
   `evidence`, and, only for `result_contract: gate_result_v1`, one nested
   `gate_result` object. The outer envelope exclusively owns outcome and
   executable evidence; E34 adds no second marker, gate, outcome, or evidence
   field.
3. The parser validates the canonical worker-control top-level shape first,
   then the nested GateResult version, bounds, collection invariants, forbidden
   markers, and gate-specific completeness against the parent-observed route.
4. The parent binds the result to entity key, entity type, source status, gate,
   durable `run_id`, and current session. The renewable session is associated
   provenance, not the replay identity; none of these fields are trusted from
   worker output.
5. The coordinator canonicalizes the validated envelope and computes an
   operation digest as SHA-256 over canonical JSON containing the stable bound
   identity and envelope; object keys are lexicographically sorted and arrays
   retain contract order.
6. Replay reads a durable operation state. `transition_applied` plus the
   expected live target returns success; `persistence_complete` resumes the
   guarded transition; a partial persistence state resumes its next operation.
   A different digest for the same stable identity is a conflict.
7. The coordinator applies individually idempotent persistence operations in
   this order: gate-summary/evidence `review` note, the `review` note with
   `record_kind: no_kickback_reason` when the result carries a non-empty
   `no_kickback_reason`, finding `review-finding` notes,
   remediation-sweep `reference` notes, I-04 change-impact `reference` notes,
   task kickbacks, then `persistence_complete`. Each suboperation has a stable
   ID derived from the run operation digest, operation kind, and stable item
   identity: finding fingerprint, sweep `class_key`, impact source kind/key,
   kickback entity key, the singleton gate-summary key, or the singleton
   no-kickback-reason key.
   Notes store it in typed metadata; kickback reasons/history store its bounded
   machine token. The target service holds the per-run lock and applies an
   identical suboperation only when no matching durable target record exists.
   A retry first reconciles the sidecar from note metadata and entity history,
   skips completed identical operations, and resumes the rest.
8. The parent applies the workflow transition exactly once from the recorded
   source to the resolved target, verifies an already-applied identical target,
   then records `transition_applied`. It releases the lease only after terminal
   worker-retirement evidence; a crash after transition but before release
   resumes release rather than repeating the transition.

Cross-entity note and task writes do not need a new distributed transaction.
Validation completes before the first write, every write has a stable replay
identity, and transition is gated on the completed operation set.

The durable replay transport is new work, not an existing result store. E34-F05
adds `result.json` and `operation-state.json` sidecars under the existing
`.shark/runs/<run-id>/` liveness directory. Under a per-run lock, `result.json`
is immutable create-once: an identical existing digest is idempotent success
and a different terminal result is rejected without replacing accepted bytes.
Only `operation-state.json` is atomically replaced. It contains the bound
entity, source status, completed operation identities, `persistence_complete`,
and `transition_applied`, but durable notes and entity history remain the
reconciliation authority after a crash between a target-store commit and a
sidecar update.
Run directories are owner-only (`0700`) and sidecars are `0600`. Creation and
replacement reject symlinks/non-regular targets, write a same-directory
temporary file with exclusive creation, fsync file and directory, then rename;
result creation uses no-replace semantics under the lock.

Both execution paths call one public ingestion boundary backed by the same
parser and coordinator. Core `shark run` calls it directly; Rider invokes
`shark run <entity-key> --apply-result=<bounded-result-file>
--run-id=<run_id> --session=<authorized-session-id>`. Recovery uses
`shark run <entity-key> --resume-run=<run_id>
--session=<authorized-session-id>` and accepts no new result bytes. Both modes
acquire the per-run lock and bind the session to the recorded entity and source
route. A run belonging to another entity, an unreachable source, or a
different envelope digest fails closed.

## I-01 ReadinessEvidence v1

I-01 remains the E34-F03 producer-to-E34-F02 consumer handoff. Its canonical
shape is reproduced here so every E34 interaction resolves to architecture.

| Field | Meaning |
|---|---|
| `assessor_verdict` | Independent UAT assessment, unchanged by an owner decision |
| `owner_decision` | Separate approval or override decision with conditions |
| `open_conditions` | Unclosed activation or acceptance conditions |
| `gate_mode` | `live` or predeclared `contract-only` |
| `activation_owner` | Feature responsible for deferred production activation |
| `closure_key` | Shark key that closes the obligation |
| `counterpart_status` | Counterpart status read live from Shark at review time |
| `review_basis` | Accumulated branch and shared-contract evidence reviewed |
| `demonstrability_disposition` | Verified-now, pending-integration, or other evidence-grounded result |

## I-02 GateResult v1

The worker-owned JSON object has these fields. Parent-owned entity, source
status, observed gate, configured outcome, common evidence, and lease fields
are deliberately absent.

| Field | Type | Required | Contract |
|---|---|---|---|
| `schema_version` | integer | Yes | Exactly `1` |
| `summary` | string | Yes | Trimmed bounded summary; no transcript or prompt content |
| `findings` | array of `Finding` | No | Unique fingerprints within the result |
| `kickbacks` | array of `Kickback` | No | Unique entity keys within the result |
| `remediation_sweeps` | array of I-03 | No | Unique `class_key` values |
| `change_impacts` | array of I-04 | No | Unique `source_kind` plus `source_key`; planning gates only |
| `no_kickback_reason` | string | Conditional | Required for blocked, hold, or cancelled roles with no kickback |

The outer final envelope's `EvidenceRef` contains `kind`, `pointer`, and an
optional bounded `summary`.
For executable evidence it also contains exact `command`, `working_directory`,
`exit_code`, runner-native `counts`, `expected_skips`, and
`unexpected_skips`. The pointer identifies the retained bounded log or report;
the envelope never embeds the log.

`Finding` contains `severity`, `class_key`, `class_statement`, `fingerprint`,
`affected_ids`, evidence pointers, `disposition`, and a conditional
`disposition_pointer`. Allowed dispositions are `open`, `fixed`,
`already_dispositioned`, `severity_conflict`, and `not_reproducible`.

`Kickback` contains `entity_key`, `target_status`, and `reason`. The target is
an opaque value validated against the target entity's workflow; no parser
hardcodes `development` or another project status.

Invariants are evaluated against the parent-observed gate and the outer final
envelope's `recommended_outcome` and `evidence`. Each configured outcome on a
`gate_result_v1` step has one parent-owned semantic role: `success`,
`route_rework`, `kickback_rework`, `blocked`, `hold`, or `cancelled`. The opaque
key still selects the transition; the role only selects validation rules.
Outcomes such as `deep_verify` can be role `success` even when they route to
another verification step.

- Every kickback key must differ from the bound main entity key, regardless of
  role, so a pre-transition write cannot invalidate the guarded source state.
- A `success` outcome contains no `open` or `severity_conflict` blocking
  finding and no kickback.
- A `route_rework` outcome contains no kickback because its configured
  main-entity transition is the rework route. A `kickback_rework` outcome
  contains at least one child/cross-entity kickback and may then transition the
  main entity as configured. `blocked`, `hold`, or `cancelled` requires a
  non-empty `no_kickback_reason` when it contains no kickback. Findings may
  accompany these cases but never substitute for the required routing
  explanation.
- Summaries are at most 1,000 bytes,
  pointers are at most 2,048 bytes, each collection has at most 100 entries,
  and the canonical nested GateResult is at most 256 KiB. These constants live
  in one GateResult model package and are tested at limit-1, limit, and limit+1,
  including empty and aggregate-size cases.
- A disposition pointer is mandatory for `already_dispositioned` and
  `severity_conflict` when a prior decision exists.

## I-03 DefectClassSweep v1

| Field | Type | Contract |
|---|---|---|
| `class_key` | string | Stable normalized class identity |
| `class_statement` | string | One-line general class, not the point instance |
| `search_scope` | array | Concrete modules, patterns, contracts, and durable records searched |
| `prior_designs` | array | Prior TD, DEC, Question, note, spec, or standard pointers considered |
| `searched_count` | integer | Number of candidate sites evaluated |
| `matching_count` | integer | Number of class instances found |
| `instances` | array | Fingerprint, site pointer, disposition, and evidence for every match |
| `fixed_count` | integer | Matching instances repaired |
| `dispositioned_count` | integer | Matching instances covered by cited decisions |
| `open_count` | integer | Matching instances still open |
| `guard` | object | Kind, implementation pointer, counterfactual verification pointer, status |
| `status` | enum | `open` or `complete` |

For a complete sweep,
`matching_count = fixed_count + dispositioned_count`, `open_count = 0`, every
instance is represented exactly once, and the guard status is `verified`. A
future instance is recurrence only when its fingerprint repeats, or when it
shares this completed sweep's `class_key` **and** its site is inside this
completed search scope — scope membership alone under a different `class_key`
is not recurrence.

## I-04 ChangeImpactSet v1

| Field | Type | Contract |
|---|---|---|
| `source_kind` | enum | Question, tech debt, change card, ADR, state change, or design divergence |
| `source_key` | string | Durable Shark or ADR identity |
| `source_pointer` | string | Authoritative local record |
| `change_summary` | string | Bounded behavioral change |
| `affected_artifacts` | array | Path, artifact kind, invalidated text/contract, disposition, optional follow-up key |
| `affected_consumers` | array | Entity key, production caller path, AC IDs, and regression-test pointer |
| `shared_names` | array | Owning name and every producer/consumer usage checked |
| `verification` | array | Bounded evidence that amendments and follow-ups exist |
| `status` | enum | `accounted` or `incomplete` |

`accounted` means each affected artifact is amended or has an existing linked
follow-up key, each shipped consumer has an assigned regression test, and no
shared-name mismatch remains unexplained.

## I-05 CanonicalAdoptionManifest v1

E34-F08 produces this manifest after its canonical bundle and workflow changes
pass validation. E34-F09 consumes it before project reconciliation.

| Field | Type | Contract |
|---|---|---|
| `schema_version` | integer | Exactly `1` |
| `source_commit` | string | Canonical Shark commit containing the changes |
| `bundle_digest` | string | SHA-256 over normalized canonical path/digest pairs |
| `changed_paths` | array | Path, prior/current digest, change class, compatibility note |
| `workflow_changes` | array | Entity type, added/changed steps, and migration concern |
| `promoted_policies` | array | Policy key, canonical source path, and originating feature |
| `override_actions` | array | Counterpart path and recommended inspect/rebase/remove action |
| `validation_evidence` | array | Commands and retained report pointers |

The manifest describes canonical adoption work. It does not authorize changes
to a consuming project's overrides.

## Epic integration candidate identity

E34-F08 adds immutable
`.shark/runs/<epic-run-id>/integration-events/<event-id>.json` records and an
atomic `.shark/runs/<epic-run-id>/integration-candidate.json` head. As shipped
(`internal/integration/event.go`, `candidate.go`), an `IntegrationEvent`
contains `event_id`, `epic_run_id`, `feature_key`, `feature_commit`,
`tracked_paths`/`untracked_paths`, and `recorded_at`. In the shipped
steady-state feature-completion path (`FeatureService.recordIntegrationEventForTerminalTransition`)
these two fields are always `nil`/JSON `null` — per-event dirty/untracked
path tracking is not how this feature tracks working-tree drift.
Working-tree drift is a **candidate**-level concern: `UpdateCandidate`
separately computes `TrackedPathDigests`/`UntrackedPathDigests` (T-E34-F08-016)
from the current working tree at update time and stores them on the
candidate itself, `omitempty`, present only when the tree was actually
dirty. A `null` `tracked_paths`/`untracked_paths` pair on every event is
therefore the correct, expected value for a clean working tree at every
completion — not a missing-evidence defect. The candidate
(`IntegrationCandidate`) contains immutable `epic_run_id`, `base_commit`,
`head_commit` (this feature's implementation name for the field originally
called `candidate_head` above), the sorted `event_ids`, `tracked_path_digests`
and `untracked_path_digests` (populated only when the working tree has dirty
or untracked paths at update time — omitted otherwise), and a single `digest`
covering the whole record. It never stores file contents. A dedicated
`prior_record_digest` field was not implemented on the candidate itself:
instead, T-E34-F08-012 archives each superseded candidate's full prior bytes
unchanged to `integration-heads/<prior-digest>.json` before publishing the
next head, so the equivalent provenance chain is recomputable from retained
archives rather than carried as a field.

Every event and candidate digest is SHA-256 over the record's Go
`encoding/json` marshaling (`computeDigest` in `internal/integration/candidate.go`
and `event.go`'s equivalent) — object keys in struct-tag declaration order,
not lexicographically sorted — with `EventIDs` pre-sorted by the caller for
stability and the object's own digest field cleared before marshaling.
Before replacing the candidate head,
the coordinator writes the prior head unchanged to
`integration-heads/<digest>.json`, so every predecessor is recomputable from
retained bytes. A run-scoped registration lock (`internal/integration/lock.go`)
plus compare-and-swap on the prior candidate digest (`internal/integration/candidate.go`)
rejects stale writers; immutable per-feature event files make parallel
completions additive rather than last-writer-wins.

The epic active-entry coordinator owns initial capture before it dispatches the
first feature. Feature completion writes one immutable event and updates the
head under lock/CAS, and `integration_review` dispatch atomically binds the
candidate head and current tracked and untracked inventory. The review rejects
an unreachable base, missing feature event, digest-chain break, dirty path
outside the declared candidate, or a candidate changed after binding. Rebase
and squash operations
create an explicit replacement record linked by `prior_record_digest`; they do
not silently rewrite the base. Unrelated interleaved commits remain visible in
the full base-to-candidate inventory and require a disposition.

Candidate records written by the current capture path carry
`path_digest_schema_version: 1`. This marker is retained even when the
tracked/untracked maps are empty and omitted by JSON serialization, so a clean
current candidate is distinguishable from a pre-schema legacy candidate that
never captured an inventory. Registered legacy candidates must be upgraded by
the authorized `shark integration migrate-candidate` operation; the operation
preserves the candidate identity, captures the current inventory, and archives
the exact predecessor before replacement.

Initial capture also writes one idempotent epic `reference` note with
`record_kind=integration-candidate-root`, the epic run ID, base, and head digest.
Feature-completion and restarted-parent callers resolve this unique nonterminal
note from the parent epic rather than guessing a run directory. A second active
record for the same epic conflicts until the first is terminally closed.
The registration suboperation ID is SHA-256 over the epic key, epic run ID,
base, and first head digest. Under the same run lock, the coordinator fsyncs the
events and head before inserting the note with that ID in metadata. On exact
retry, a matching head with no note repairs only the missing note; a matching
head and note is success; conflicting bytes or a note whose referenced head is
absent or corrupt fails closed without reconstruction. The parent cannot
acknowledge active entry or dispatch a feature until both halves reconcile.

Already-active epics without a pre-execution record are not allowed to infer a
base from the current merge base. An operator must explicitly backfill a
verified base plus the complete feature/event inventory through a validated
command, or the epic remains blocked from `integration_review`. The exact
surface is `shark integration backfill <epic-key> --epic-run-id=<run-id>
--base=<full-commit> --events-file=<bounded-v1-json>
--session=<authorized-session-id> [--dry-run]`. The session must hold the epic's
active claim. Dry-run performs all Git, path, event uniqueness, digest, and CAS
checks without writes. Success creates immutable events/head only when no head
exists and adds one idempotent epic `reference` note with
`record_kind=integration-candidate-root`, run ID, base, and head digest so later
feature completions and restarted parents can discover the record. Unreachable
bases, incomplete/duplicate events, digest/path mismatches, or a conflicting
existing head fail with no mutation. This is a new sidecar model and service
boundary; no existing entity database column or result record is assumed.

## Override baseline architecture

Shark stores digest provenance at
`<resolved shark_data_path>/.shark-override-baselines.json`, outside the
user-owned override subtree. The file has a schema version and a map from
normalized relative canonical path to SHA-256. It contains no override bytes
or summaries.

- Status compares override bytes with the current embedded canonical bytes and
  the recorded baseline.
- Upgrade and dry-run classify an override with no trustworthy baseline as
  `baseline_unknown`; neither operation creates or advances baseline metadata.
- Acknowledge records the current embedded canonical digest after explicit
  manual reconciliation.
- Missing, corrupt, untrusted, or mismatched metadata never implies current;
  it produces `baseline_unknown` or an actionable validation error.

## Compatibility and migration

- Route-step YAML gains `result_contract: legacy|gate_result_v1`. Omitted means
  `legacy`; unknown values fail workflow validation. The canonical adoption
  matrix is: epic `feature_review`; feature `specification`, `test_planning`,
  `task_review`, `code_review`, `qa`, and `approval`; tech-debt `triaged` and
  `in_progress`; and change-card `development`, `code_review`, and `qa` opt
  into `gate_result_v1`. These are the agent-owned planning, review, approval,
  and resolution steps that can produce findings, sweeps, or I-04 impacts.
  Epic `integration_review` (added by E34-F08) stays `legacy` — it did not
  exist in the shipped epic workflow when this matrix was fixed at T-E34-F05-005
  and has not since been migrated. Question
  `ready_for_resolution` remains a human `pause`: the validated Question
  resolution service, not worker output, persists its I-04 reference note.
  ADR adoption uses a new parent-owned `shark impact record <entity-key>
  --source-kind=adr --source-key=<ADR-ID> --source-pointer=<path>
  --impact-file=<bounded-I-04-json>` boundary backed by the same validator and
  typed-reference persistence service; workers do not write it directly.
  Other steps remain `legacy` unless a later versioned migration names them.
  `shark next` exposes the resolved value, and both Rider and the core runner
  consume that same resolved field. Whole-file project overrides must
  deliberately adopt the new field.
- Every `gate_result_v1` step also declares `outcome_roles`, with exactly one
  `success|route_rework|kickback_rework|blocked|hold|cancelled` role for every
  configured outcome and no extras. Missing or unknown roles fail workflow validation. `shark next`
  exposes both the opaque outcome map and role map so Rider and the core runner
  enforce the same completeness invariant.
- Once a gate selects `gate_result_v1`, a missing or malformed nested payload
  fails closed; it never falls back to legacy directives.
- Existing note records remain readable and need no database migration.
- Existing projects with no overrides receive unchanged upgrade behavior plus
  zero-valued override summary fields.
- Existing overrides classify as `baseline_unknown` until explicit operator
  acknowledgement records the reviewed current canonical counterpart.
- Route-based workflow additions are reconciled by whole-file override owners;
  Shark never patches project workflow YAML automatically.

## Security and privacy

- Reject absolute, escaping, symlinked, and non-regular override paths.
- Validate JSON top-level types before field access.
- Bound text and collections and reject known credential, rendered-prompt, and
  transcript markers.
- Store and print digests and relative pointers, not file content.
- Bind gate results to the parent-observed entity, source status, outcome set,
  and lease; ignore any worker attempt to assert those identities.
- Open run/event/result paths relative to the resolved project root with
  no-follow semantics, owner-only permissions, regular-file checks, bounded
  reads, and same-directory atomic writes.

## Verification strategy

- Shared contract fixtures exercise Rider documentation and core runner code.
- Content tests verify every producer and consumer references the canonical
  interaction and no duplicate field list drifts.
- Service tests cover partial persistence, parent restart under a replacement
  session, exact/conflicting replay, crash after `persistence_complete`, crash
  after transition before release, and terminal worker retirement.
- Workflow tests cover each tier and final integration authority.
- Override tests cover all classifications, acknowledge-only baseline
  transitions, dry-run and mutating-upgrade override immutability, symlinks,
  corrupt metadata, deterministic output, and content non-disclosure.
