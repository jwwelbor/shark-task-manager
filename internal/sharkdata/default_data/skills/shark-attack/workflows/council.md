# Council: route and resolve material questions

## Goal

Define the boundary between a routine question (the E39 `Q###` loop
`route-question.md` implements) and a material question — one that needs
a council ruling. This file owns that boundary, the bounded council inbox, and
the council's sprint ceremonies. `deliberate.md` owns how the council reaches
and records a ruling.

## The material threshold

A question is material when it trips any `context/operating-model.md`
Axis-1 Council criterion — specialists disagree, a cross-feature or
cross-epic contract is missing or inconsistent, the change has high blast
radius, the change is irreversible, or a worker cannot proceed safely from
project evidence — or when it is not scope-bounded and single-role within
one of three named impact areas: **scope** (product intent or feature/epic
scope), **architecture** (a structural or contract decision), or
**quality-gate** (an existing quality gate is blocked). Link to
`context/operating-model.md` for the Axis-1 criteria rather than
re-deriving them here.

A question that is scope-bounded, single-role, and touches none of those
three impact areas is routine. It never reaches this file.

## Category vocabulary → default path

Every worker-reported `category` value from
`context/worker-control-schema.yaml` (`product|requirements|architecture|
quality|process`) resolves to exactly one default path below. `product`,
`architecture`, and `quality` name the threshold's three impact areas, so
they default to this file; `requirements` and `process` default to the E39
`Q###` loop. The threshold statement above is each row's single tie-break
rule — it can move a `product`/`architecture`/`quality` question to routine
when it is scope-bounded and single-role, and it can move a
`requirements`/`process` question to material when it trips an Axis-1
criterion. No category is left without a default, and none is routable to
both paths without this shared rule deciding it.

| Category | Default path | Off-default when |
|---|---|---|
| `product` | Council (this file) | scope-bounded, single-role, no cross-entity impact → routine |
| `architecture` | Council (this file) | scope-bounded, single-role, no cross-entity impact → routine |
| `quality` | Council (this file) | scope-bounded, single-role, no cross-entity impact → routine |
| `requirements` | `route-question.md` (E39 `Q###`) | trips an Axis-1 criterion above → material |
| `process` | `route-question.md` (E39 `Q###`) | trips an Axis-1 criterion above → material |

## Routine path

A routine question creates no `docs/council/` artifact. Route it through
`route-question.md`'s full mint-through-resolve E39 `Q###` loop instead —
this file does not duplicate that procedure. The responder still checks
`docs/product/direction.md` first.

## Dispatch topology

Council seats always run in parallel and read-only; `deliberate.md` owns that.
Any **building** that follows a ruling still applies the execution topology
`coordinate.md` resolved in its own step 2 — `Sequential`, `Parallel with
ownership`, or `Parallel with isolation` — the same way `batch.md` does. See `context/operating-model.md` for the topology
definitions and degradation rule, and `execute-wave.md` for the parallel
wave mechanics; this file does not restate either.

## Route a material question

A material question gets one `Q###` with the responder `council`, and the
council answers it. Follow `deliberate.md` from start to finish: it checks for
an earlier ruling, opens the Question, seats the council, rules, records, and
releases the waiting work.

- Don't file an escalation and pause. A material question ends in a ruling, or
  in a Question for the client under `context/client-escalation.md`.
- Never open a second Question or a parallel record for the same matter,
  except the client Question that file describes.
- The asking entity's claim stays alive by heartbeat while the seats work. It
  is released only when the council holds the work for the client; for work
  inside provisional scope under a provisional ruling, the claim stays.
- Older records under `docs/council/escalations/` stay readable. If one is
  still `unresolved`, take its question through `deliberate.md` and add a
  pointer to the ruling.

## Council inbox and acknowledgement

Store in-flight council messages below `docs/council/inbox/<member-id>/`
per `context/message-schema.md`'s inbox contract. Keep the body to the
context needed to act — no rendered prompts, credentials, access tokens,
unrestricted worker output, absolute paths, or paths that escape
`docs/council/`.

After acting, write the result where it belongs: a ruling as `deliberate.md`
step 7 says, and an execution handoff as a bounded artifact in
`docs/council/handoffs/`, following `context/message-schema.md`.

Acknowledge or remove the inbox message only after the durable artifact is
present. Repeating an acknowledgement for an already acknowledged message is
a no-op.

Reuse an artifact ID only for byte-equivalent content. Report a conflicting
ID and preserve the first artifact; never overwrite it.

## Ownership boundary

Writing a council artifact does not claim work, release a root lease, or
advance a root workflow state. Use the existing Shark Rider, sprint, notes,
context, and claim procedures for those operations.

## Sprint ceremonies

Sprint planning and retro are council ceremonies. During planning, the
product-manager chairs and supplies capacity, velocity, readiness, and
planning evidence; the business-analyst confirms acceptance-criteria
readiness. Fill the sprint from the standing direction,
and record the scope as one ruling.

After a sprint closes, the tech-director chairs retro using the existing retro
report. Record only a bounded entry in `docs/council/decisions/`: report pointer,
adopted process decisions, and follow-up owners. Do not copy the report, rendered prompts,
credentials, tokens, or unrestricted transcripts into the record.

## Sprint authority

A sprint is started, closed, or has named items added by the owner, or by the
coordinator on a council ruling that **names that sprint**. A general ruling on
direction or priority isn't enough, and neither is a finished backlog.

- **Add:** the ruling names the sprint and the specific items to add. On a
  sprint that is not in `planning`, confirm with the user unless the ruling
  names its current status.
- **Start:** the ruling states the sprint's goal and its scope.
- **Close:** the ruling says what happens to unfinished items, and an accepted
  sprint goal review exists. The product-manager seat reviews the goal against
  a demonstrated result, before and after. Nobody who built the work accepts
  it. If the goal wasn't met, reject the review; the sprint stays open.
- The ruling stands in for the owner's confirmation in the sprint workflows,
  to add named items, to start a planning sprint, or to close an active one,
  and only through the commands below. Without a ruling, those workflows ask
  the owner as before.
- A ruling never archives a sprint, and never releases `pass` from the
  `closing` step. That step still needs the user's explicit confirmation and a
  confirmed retro (`prompts/sprint/closing.md`, `skills/sprint-analytics`).
- Closing a sprint isn't a public release and doesn't spend money. Either one
  is tested against `context/client-escalation.md` on its own.

The commands are the ones `skills/sprint-planning/workflows/plan-sprint.md`
uses for adding items and `skills/sprint-execution/workflows/run-sprint.md`
uses in Step 4:

```sh
shark sprint add <S###> <KEY> --json
shark sprint start <S###> --json
shark sprint goal-review <S###> --goal=... --before=... --after=... \
  --reviewer=product-manager --outcome=accepted --json
shark sprint close <S###> [--carryover=next|backlog] --json
```

All five `goal-review` flags are required, and `close` is refused unless the
latest goal review is accepted.

### Held work in an active sprint

Several sprints can be active at once, so a client hold on the last item of one
sprint doesn't block the next. The options are below. Each still needs the
ruling described above for any sprint it starts, adds to or closes.

- Start the next sprint and add unheld items to it. The held item stays where
  it is.
- Close the sprint that holds the item. The goal review still applies. If the
  sprint goal isn't met without the held item, reject the review and leave the
  sprint open. `--carryover=next` moves unfinished items to a `planning` sprint,
  never to one already active; it creates one if none exists.
  `--carryover=backlog` takes them out of the sprint.
- Run unheld work outside any sprint with `/shark-rider run <key>`.

An item can be assigned to only one sprint at a time. With several sprints
active, `shark sprint next` without a key draws from all of them, so name the
sprint you mean: `shark plan <S###> --json`.

`shark sprint add` rejects idea keys. Convert the idea first, then add the new
key. A task can be added directly:
`shark idea convert task <idea-key> --epic=<E##> --feature=<E##-F##>`.

## Result

A routine question stays in the ordinary E39 `Q###` loop. A material question
gets one council `Q###`, one ruling in the project's decision record, and one
line in `docs/product/direction.md`. The owning coordinator retains
workflow-transition and root-lease authority throughout.
