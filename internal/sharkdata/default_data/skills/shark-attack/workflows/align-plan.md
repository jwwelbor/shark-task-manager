# Align the plan: keep `shark plan` true to the direction

## Goal

`shark plan` is what builders follow. If it offers something the standing
direction doesn't put first, the direction is only a document. After every
ruling, and whenever the council reviews what is next, make the two agree.

The coordinator runs this after a ruling, or when `workflows/whats-next.md`
finds a mismatch. A seat may point out a mismatch but never changes Shark.

## Match the view to the ruling

Bare `shark plan` ranks epics only. It never shows a sprint, a bug, a change
card, tech debt or a Question hold. Check each ruling on the view that can show
it:

| The ruling is about | Check it with |
|---|---|
| An epic | `shark plan --json` |
| A feature or task | `shark plan <epic-key> --json`, then `shark plan <feature-key> --json` |
| A sprint or a sprint item | `shark plan <sprint-key> --json` or `shark plan sprint --json` |
| A bug, change card or tech debt | `shark plan bugs --json`, `shark plan change-cards --json` or `shark plan tech-debt --json` |
| An item held on a Question | `shark question blocking-for <entity-key> --json` |

## 1. Compare

Run `shark plan --json`. For the epic it offers, and for each epic a ruling
touched, read one level down with `shark plan <epic-key> --json`. Keyed planning
never writes: for an epic whose children are all finished it only previews the
status change that would follow. Read
an active sprint with `shark plan <sprint-key> --json`. Read the other views
the table above names for each ruling in force.

Compare what comes back with `docs/product/direction.md` and the roadmap:

- Is the first choice what the direction puts first?
- Does it offer work that was deferred, dropped, or is waiting for the client?
- Does it report a tie that the direction has already settled?
- Does it pause, and does the reason still hold?
- Is there work the direction needs that isn't in Shark at all?

## 2. Correct the stored order

Change the input that produces the wrong answer. `shark plan` ranks each level
differently:

| Level | Ranked by, in this order | Correct it with |
|---|---|---|
| Epics | Unfinished `depends_on` and `blocks` links; then `follows` links; then priority (high, medium, low) | `shark link <later> <earlier> --type=follows`, `shark unlink <later> <earlier> --type=<type>`, `shark update <epic> --priority=<level>` |
| Features in an epic | Execution order | `shark update <feature> --order=<n>` |
| Tasks in a feature | Execution order, then priority | `shark update <task> --order=<n>` |
| Sprint items | Sprint position; then execution order; then priority | `shark sprint reorder <sprint> <key> <position>` |
| Bugs, change cards, tech debt | Severity or priority | `shark update <key> --severity=<level>` or `--priority=<n>` |

- Use `follows` for "we want this first". Use `depends_on` only when the later
  work truly can't be done without the earlier work.
- Remove a link that no longer holds. A stale dependency silently overrides
  every priority.
- Business value and the wording of a ruling don't change the ranking. Set
  business value as information, not as a way to reorder.
- Leave a tie alone when the work really can run in parallel.
- Park or defer work the direction puts off, through its own workflow, with
  the ruling ID as the reason. Don't lower its priority and hope.
- An open blocking Question holds an item only in `shark plan <sprint>`,
  in standalone collection plans (bugs, change cards, tech debt) and in
  `shark next <key>`. It does **not** hold the item in bare `shark plan` or
  `shark plan <epic|feature>`, so don't park or reorder an item merely
  because a Question holds it.
- A draft epic or feature has no `on_hold` transition. Order unstarted draft
  work behind earlier work with `follows` links (epics) or `--order`
  (features, tasks). Use `shark status set <key> on_hold --reason='<ruling ID>: ...'`
  only for in-flight items whose current step allows `on_hold`.
- Create missing work as a draft with the ruling ID. Don't specify it here.

Change only what a client or council ruling supports. If `shark plan` is wrong
for a reason no ruling covers, that is a question for
`workflows/deliberate.md`, not a quiet edit.

## 3. Check

Run the matching view again for each ruling you applied, and the keyed reads you
corrected. Repeat until each view matches the direction, or name exactly what
prevents it.

An item that a view leaves out only because an open blocking Question holds it
is aligned when `shark question blocking-for <entity-key> --json` lists that
Question and the item's stored order is right. Don't wait for a held item to
appear.

A ruling to hold or defer an item is met only by something that outlasts the
answer: a deferral made as section 2 describes (`on_hold` where the step allows
it, otherwise `follows` links or `--order`), or an open blocking Question other
than the ruling's own, such as `<client-Q>`. The ruling's own Question is not
such a hold, because it ends when the answer is recorded. Read any view it
held an item out of again after that.

Add
one decision note per changed entity: the ruling ID, the old value and the new
one.

If a correction is refused, report the refusal. Don't force it.

## Result

A builder who reads the matching view gets the work the direction puts first, and
every change to the order traces to a ruling.
