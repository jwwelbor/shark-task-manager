# Deliberate: run the council and rule

## Goal

Answer one question of product direction, roadmap, priority, architecture or
experience, record the ruling, and pass it to the people building. Use it for
a request such as "use the shark-attack council to resolve X", and for every
question `council.md` classifies as material.

The council **rules**. It doesn't hand its homework back to the client. Only
an outcome that meets `context/client-escalation.md` goes to the client.

The session that runs this file is the **coordinator**. It owns every Shark
mutation and every file written here. A seat only reads and advises.

## 1. Look for an earlier ruling

Read `docs/product/direction.md`.

- If an open Question asking this matter has current responder `client` (call it
  `<client-Q>`), apply the first matching branch below:
  1. If a provisional ruling in force covers the matter and the new work stays
     within provisional scope (easy to undo, no unapproved spend, not
     overturning a ruling marked `client`): deliver it, cite `<client-Q>`, add
     the work to the provisional row in `docs/product/direction.md`, answer any
     open `council` Question per step 8 ordering (on `<council-Q>` only), and
     stop.
  2. If an unanswered `council` Question sits beside `<client-Q>` from an
     interrupted escalation: finish the remaining steps on `<council-Q>` only.
     If a new waiting item `B` also arrived, ensure `<client-Q>` is marked
     `--blocking` (if needed), linked to every waiting item (previous and `B`),
     and verified with `blocking-for` before calling `shark question supersede`
     on `<council-Q>`.
  3. If `<client-Q>` is already `--blocking` and a new waiting item cannot
     safely continue: run
     `shark link <client-Q> <entity-key> --type=question_blocks` (link the
     actual waiting item, not its parent), verify with
     `shark question blocking-for <entity-key> --json`, release any active
     claim with a bounded handoff (`workflows/resume.md`), report, and stop.
  4. If `<client-Q>` is non-blocking (`open` or `answering`), no provisional
     ruling covers the matter, the new waiting item cannot safely continue, and
     no client write is running concurrently: check that no unintended
     pre-existing `question_blocks` edges would be activated, run
     `shark question update <client-Q> --blocking`, then run
     `shark link <client-Q> <entity-key> --type=question_blocks`, verify with
     `shark question blocking-for <entity-key> --json`, release any active
     claim with a bounded handoff (`workflows/resume.md`), report, and stop.

  In all four cases: never answer, replace or supersede `<client-Q>`, and launch
  no seats.
- If a standing ruling covers the question and its "Reopens when" condition isn't met, answer from it, name its ID, and stop. Launch no seats. If an open Question asked this and its current responder is `council`, record the answer on it as step 8 describes. If its responder is a role, leave it to `workflows/route-question.md`.
- If the condition is met, or there is new evidence the ruling didn't have,
  continue and say which ruling is being reopened.
- Only the client overturns a ruling marked `client`. New evidence against one
  goes to the client under `context/client-escalation.md`.

If the file doesn't exist, create it in step 7. On that first run, look
through the existing decision records and list the rulings that are plainly
still in force. Copy what the record says; don't infer a ruling from silence.

## 2. Open the Question

Search existing Questions for the same decision first
(`skills/question-management/SKILL.md`, and `shark question open-by-responder
client --json` for the client's). Reuse a match that is still `draft`. Reuse
one already configured for `council`. One whose current responder is `client`
is never reused, replaced or superseded (except linking or marking `--blocking`
as step 1 describes): stop as step 1 says. One configured
for a role can't be reconfigured: open a new one, and supersede the old one
after the new one is linked.

Pass free text (the asker's words, a client answer, worker evidence, a
ruling) in single quotes, writing an embedded `'` as `'\''`, or from a quoted
heredoc. In double quotes the shell expands `$` and backticks.

```sh
shark question create '<decision to make>' --summary='<one paragraph>' \
  --requester='<who asked>' [--blocking]
shark question configure-workflow Q### --resolution-owner=tech-director \
  --responder=council
shark link Q### <entity-key> --type=question_blocks   # only when work waits
```

- Add `--blocking` and the link only when a named item can't safely continue
  without the answer. Without `--blocking` the link holds nothing.
- Configure before linking.
- Link the item that is actually waiting. A link to its parent doesn't hold
  the item in sprint selection.
- Don't claim the Question yet. Its lease would run out while the seats work.

A worker's `needs_council` reply carries only `evidence`. Write the question
from that evidence.

## 3. Gather the evidence

Follow "Collect the evidence" in `workflows/whats-next.md` to produce one
packet. Limit it to what bears on the question. Reuse a recent packet when
nothing relevant has changed since.

## 4. Choose the seats and write the brief

Choose seats from the table in `context/council-seats.md`. Seats named in the
request replace the default. A question that needs one role doesn't need a
council: give it to that role.

Write one brief, the same for every seat, beside the packet in the project's
working-artifact folder (`dev-artifacts/YYYY-MM-DD-council-<slug>/` unless the
project uses another):

1. The request, in the asker's exact words.
2. The decision to make, and the options that are really open. Always include
   doing nothing.
3. What is known, with sources. Mark anything unproven "check this if your
   answer rests on it".
4. Any deadline, and the budget already approved.
5. The same questions for everyone. Always ask:
   - Is this needed now, next, later or never?
   - Which persona does it serve, and which success criterion does it move?
   - What would you drop or delay to make room?
   - What would change your mind?

Keep the brief neutral. Don't state a preference, name a favourite, or tell
seats to be hard on one option. Agreement that the brief asked for proves
nothing.

## 5. Get the answers, separately

Launch every seat at the same time as its own host subagent, read-only, with
the handoff in `context/council-seats.md`. Don't show a seat another seat's
answer, and don't tell it what the others think.

- Load each persona with `shark agent get <role>`. If one doesn't load, report
  the missing seat. Don't replace it silently.
- If a seat doesn't return, ping it once, then replace it once. If it is still
  missing, go on and name the gap in the ruling.
- If the host can't launch subagents, take the seats one at a time yourself
  and say in the ruling that they weren't independent.

## 6. Join once

Wait for every seat, then join the answers one time.

- Where seats disagree about a **fact**, check the fact. Don't ask again.
- Where they disagree about **judgment**, the chair (the tech director) decides
  on the evidence. Don't count votes and don't average the positions.
- Prefer the smallest option that moves the goal and can be undone.
- Keep the dissent. Someone will need it if the ruling is reopened.
- If product documents are missing, say so in the ruling. Rule on the evidence
  there is, and don't invent a direction.

Then apply the test in `context/client-escalation.md` to the **outcome**:

| Result | Next |
|---|---|
| Doesn't meet the test | Council ruling. Continue with step 7. |
| Meets it, and work can wait or would be hard to undo | "Hold for the client" in that file. Nothing is recorded as a ruling yet. |
| Meets it, urgent, easy to undo, and not overturning a `client` ruling | Provisional ruling. Open the client Question that file describes first, then continue with step 7. |

## 7. Record the ruling

Write the record first and the index second.

**The record** goes where the decision already belongs:

| Ruling | Record | Resolution kind |
|---|---|---|
| Direction, roadmap, priority, sprint | Decision Log in `docs/product/progress.md` | `product_decision` |
| Architecture | An ADR, plus the document it affects | `architecture_decision` |
| One feature, task, bug or change | That entity's own document | `feature_change` |

Give each Decision Log entry its own heading, so that the pointer
`docs/product/progress.md#<anchor>` leads somewhere; Shark checks only that
the file exists. If the file is missing, create it with a `## Decision Log`
section. If the project keeps decision files elsewhere, write the full record
there and link to it from the log entry.

A record states the question, the ruling and why, who sat, where they
differed, what isn't being done now and what brings it back, and the evidence.
If the ruling changes the order of work, update the roadmap too.

**The index** is `docs/product/direction.md`, one row per ruling in force:

```markdown
# Standing direction

Rulings in force. Read this before you choose, scope or design work.
Only the client overturns a client ruling.

| ID | Ruling | By | Applies to | Reopens when | Record |
|---|---|---|---|---|---|
| R-2026-01-15-01 | Finish import before export | council | E04, E06 | Import is accepted | [record](progress.md#r-2026-01-15-01) |
```

- `By` is `client`, `council`, or `provisional (Q###)`, where `Q###` is the client Question.
- A provisional row also lists the work built on it, so that it can be undone.
- Replace the row when a ruling is replaced. The record keeps the history.
- Keep it short enough to read in full on every turn.

Commit both files the way the project commits its documents. If you may not
commit, say that they are uncommitted.

## 8. Pass it to the builders, then release the work

Do these in order. **The hold on linked work ends the moment the answer is
recorded on the Question**, not when the Question is resolved, so everything a
builder needs must be in place before that.

1. Update Shark to match the ruling, and nothing beyond it:
   - work to create, defer, park or cancel;
   - priority, order and dependencies, by running `workflows/align-plan.md`
     until `shark plan` offers what the ruling puts first;
   - sprint membership, and starting or closing a sprint under
     "Sprint authority" in `council.md`.
2. Add a decision note with the ruling ID to each affected entity, and link
   the record to it. The note is what reaches a builder on an older branch.

   ```sh
   shark notes add <key> --type decision '<ruling ID>: <ruling in one sentence>'
   shark related-docs add "<ruling ID>" <record-file-path> --<epic|feature|task|bug|change|tech-debt>=<key>
   ```

   `related-docs add` links one entity per call, so run it once for each
   affected entity. Give it the record's file path without an `#anchor`. A
   sprint ruling gets only the decision note.

   If any change in 1 or 2 fails, do not respond on the Question. Report the
   failure and keep the hold until the change is made.

3. Record the answer last:

   ```sh
   shark claim Q### --by=council --json          # keep the session ID
   shark question respond Q### --session=<sid> --responder=council \
     --summary='<ruling ID>: <ruling and reason>' --evidence-pointer=<record-path>
   shark question resolve Q### --session=<sid> --resolution-owner=tech-director \
     --resolution-kind=<kind> --resolution-pointer=<pointer>
   shark release Q### --session=<sid>
   ```

   The answer summary is limited to 1,000 bytes. Set `--resolution-kind` and
   `--resolution-pointer` as the table in `skills/question-management/SKILL.md`
   says, and make every file the pointer names exist. Two rules matter here:
   a `product_decision` always points at `docs/product/progress.md#<anchor>`,
   even when the full record sits in another file that the log entry links to,
   and the other kinds' pointers take no `#anchor`.

   Keep the session through `resolve`. If a call fails, fix the cause and
   repeat that call. Don't open a second Question for the same ruling.

If a worker is still waiting for the answer, deliver it through
`workflows/resume.md`.

The council doesn't dispatch builds. Work it has made ready runs through the
ordinary keyed Rider and sprint loops.

## 9. Report

Tell the client in a few lines: the ruling and its ID, why, any dissent that
matters, what changed in Shark, what `shark plan` offers now, and what is waiting for them. Don't ask them
to confirm a ruling the council was entitled to make.

## Result

One Question, one record, one line in `direction.md`, and a `shark plan` that
agrees with them. The next session finds the ruling without being told.
