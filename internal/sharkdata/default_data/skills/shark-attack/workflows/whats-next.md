# What's next: status and next step

## Goal

Say where the project stands and what to do next, from live evidence. Use it
for "where are we?" and "what should we do next?", and as the evidence step of
`workflows/deliberate.md`. For one named entity, read that entity instead.

This procedure plans. Don't claim work, advance an entity, start or close a
sprint, or begin building here. Apart from the correction below, don't change
Shark. Never use `shark next`: it can move an entity
while it looks for work. Every `shark plan` form is read-only.

## Choose the mode

- **Status:** current sprint, work in progress, blockers and remaining gates.
  Write no file.
- **Next step:** the status, plus one recommendation, saved as a snapshot.
- **Evidence only:** the packet for `deliberate.md`, limited to its question.

## Collect the evidence

Give this to one read-only researcher on an economical, capable model. It
writes nothing; it returns one packet with the time of collection, and the
coordinator saves it. Every later reader uses the packet and doesn't search
the repository again.

Live state, from the repository root:

```sh
git status --short --branch
git worktree list --porcelain
shark sprint list --json
shark plan --json
shark list bugs --json
shark list tech-debt --json
shark list changes --json
shark idea list --json
shark recent 50 --json
shark question list --status=open --limit=100 --json
shark question list --status=answering --limit=100 --json
shark question list --status=ready_for_resolution --limit=100 --json
shark question open-by-responder client --json
```

For each active sprint:

```sh
shark sprint get <sprint-key> --json
shark sprint backlog <sprint-key> --all --json
```

- The full sprint backlog is the authority on each item's status. Planning
  views, summaries and percentages are not.
- Use the recent list to catch new work the sprint doesn't show yet. Skip
  items whose workflow marks their status as terminal. Being recent doesn't
  make an item important.
- Read a candidate and its blockers with `shark get <key> --json`.
- Look at open pull requests and their checks when work has a branch. If they
  can't be read, say so. Don't report them as clean.

Documents, only the ones that exist and matter here:

- `docs/product/direction.md`;
- `docs/product/` for the vision and success criteria, and the personas in
  `docs/personas/` or D08;
- `docs/plan/product-critical-path.md` and
  `docs/plan/product-delivery-roadmap.md`, or the project's own roadmap;
- the active sprint's record, and the plans of candidate entities;
- decisions and evidence from the last seven days;
- architecture documents, when a candidate depends on them.

List expected documents that are missing. Don't fill the gap by guessing.

## Reconcile before recommending

When sources conflict, this order decides:

1. Client rulings in force.
2. Council rulings in force.
3. The critical path.
4. The goal of the active sprint, and live Shark state.
5. The roadmap and entity plans.
6. Recent evidence.

Name a conflict and which source wins. If it prevents safe sequencing,
settling it is the next step. Finished children, a high percentage, an
existing file or green checks don't prove that something is done; check the
entity's own state and the evidence for its current gate.

## Check that `shark plan` agrees

Compare what `shark plan` offers with the rulings in force and the roadmap.
Bare `shark plan` ranks epics only, so check a sprint, bug, change card, tech
debt or held item on the view `align-plan.md` names under "Match the view to the
ruling".
Report every mismatch in the packet: work offered that was deferred, a settled
tie, a stale dependency, or needed work that isn't in Shark. In next-step mode
the coordinator corrects a mismatch that a ruling already settles, using
`align-plan.md`. That is the only change to Shark this procedure makes. In the
other modes, only report it.

## Recommend

Skip this section in status and evidence-only modes.

Ask the product manager and the tech director for the next step, using the
handoff in `context/council-seats.md`. Both read the same packet, answer at
the same time, and don't see each other's answer. The product manager looks
for the smallest step that best serves the sprint goal and the roadmap. The
tech director tests dependencies, blockers and delivery gates. Join their
answers as `workflows/deliberate.md` step 6 describes.

- **The step follows from the roadmap and rulings in force:** recommend it. No
  Question and no new ruling are needed.
- **It would change the roadmap, priorities or scope, or start a new
  feature:** that is a question for the full council. Run
  `workflows/deliberate.md` with this packet.

Recommend exactly one step, by Shark key when it has one. If the evidence
supports none, name the decision or dependency that has to clear first.

## Save the snapshot

In next-step mode, keep one current snapshot at `docs/plan/next.md`: time of
collection, status, recommendation, why it beats the alternatives, conflicts
and unknowns, what is waiting for the client, and the sources.

Before replacing it, copy the old one unchanged to
`dev-artifacts/YYYY-MM-DD-HHMM-whats-next/next.md`, named for its own
collection time. If a different file is already there, use another name. Check
the copy before you overwrite the original. If anything fails, leave the
original in place.

## Report

1. Where things stand, and the gate that remains.
2. The one next step.
3. Why, in a sentence or two.
4. Conflicts, blockers and anything waiting for the client.
5. Whether `shark plan` agrees with the direction, and what was corrected.
6. Links to the plans and evidence behind it.

Link to implementation steps instead of copying them. Give no time estimates.
