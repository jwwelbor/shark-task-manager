---
feature_key: E07-F46-route-work-by-model-or-model-class-across-claude-c
epic_key: E07
title: Route work by model or model class across Claude, Codex and agy
description: Workflow steps ask for a model class or a specific model. A project maps classes to Claude, Codex and agy models in one config block, with ordered fallback and a check that a reviewer is not the model that did the work. Replaces the useful part of cancelled epic E41.
---

# Route work by model or model class across Claude, Codex and agy

Status: draft for owner review, 2026-12-22. No code yet.

## Problem

1. **Shark can't run agy.** `shark run` starts only the Claude and Codex CLIs. agy has been used by hand, and only a note records it.
2. **Changing models means copying workflows.** Each step pins one provider and model. `agent-history`, `agentmap`, `frostgrave-builder` and `wwgm` each carry a copy of the workflow, so they will not pick up the move to Claude-first reviews (CC-055).
3. **Pinned model names go stale.** `gemini-4-argon-high` reviewed E31-F01 on 2026-11-27. On 2026-12-22 agy rejects that name.
4. **There is no automatic fallback.** When Codex ran out of quota, work stopped until someone chose a replacement.
5. **Nothing checks independence.** Shark doesn't keep which model did the work, so it can't tell when a model reviews itself.

## What a user can do when this ships

- Say "use the deep class" or "use exactly this model" for any step, in one config block.
- Run any step on Claude, Codex or agy.
- See which model each step will use, and why, before running anything.
- Keep working when a CLI is missing or out of quota.
- Be told when a reviewer would be the model that did the work.

## Design

### Classes

Three classes: `deep`, `balanced` and `fast`. Shark already validates these names as `capability_profile` in the shark-attack roster, so routing uses the same Go constant. E41's proposal called them Frontier, Working and Eco.

| Class | For | Claude | Codex | agy |
|---|---|---|---|---|
| `deep` | design, final review | opus | Sol | *decision 1* |
| `balanced` | code, tests, tasks | sonnet | Terra | *decision 1* |
| `fast` | mechanical steps | haiku | Luna | *decision 1* |

The Claude and Codex pairs are the owner's existing mapping in `development-workflows.md`. Fable and Astra stay out of the classes and are requested by name.

A class says how capable the model must be. It is separate from size and from the complexity tier, and neither one selects a class.

### Workflow steps

A step names a class instead of a provider and model:

```yaml
approval:
  class: deep
  effort: high
  independent_of: [task.development]
```

`provider` and `model` keep working, so existing workflow copies still load. A step may not set both forms. The shipped steps keep today's models: opus becomes `deep`, sonnet `balanced` and haiku `fast`. Feature code review is the one proposed exception (decision 2).

### Project config

```json
"routing": {
  "classes": {
    "deep": ["claude:opus", "codex:<model>", "agy:<model>"]
  },
  "steps": {
    "task.development": "agy:<model>",
    "feature.approval": "deep"
  }
}
```

- A route is `launcher:model`. A class is an ordered list of routes, and the first usable one wins.
- A project list replaces the shipped list for that class. Lists are never merged.
- A `steps` value is a class or a single route. It also overrides pins in an old workflow copy, so those projects can switch without editing it.
- Shipped classes list Claude only. Codex and agy names depend on the account and change often, so they belong in project config.

### Choosing the route

One Go function chooses the route. `shark next`, `shark run` and the listing command all call it. First match wins:

1. `--route <class or launcher:model>`, for the next worker step only
2. `routing.steps` in project config
3. the workflow step

Shark then takes that class's list, drops routes that fail the independence check, and picks the first whose CLI is installed. The prompt is rendered after this, so it can see the class (E07-F47 needs that).

`shark admin routes` lists every step with its class, chosen route, where the choice came from, and any missing CLI. It starts no model.

### agy launcher

It follows the Claude and Codex launchers, which are under 175 lines each. Checked on 2026-12-22:

- `agy -p` ran a shell command and wrote a file without prompting.
- `--model gemini-4-neon --effort low` works, so effort stays a separate setting.
- Some models lack some efforts. Carbon rejects `xhigh`, and Shark treats that as a rejected model.
- `--print-timeout` defaults to no limit, so long steps aren't cut off.
- Replies can include narration before the result. The launcher must handle both result formats Shark uses.
- It can also run Claude models. The launcher therefore doesn't tell you who made the model.
- Running out of quota exits with code 3 and returns a JSON error. An unknown model exits with 1.

### Fallback

| What happened | Action |
|---|---|
| CLI missing, model rejected, not signed in, or out of quota before any work | Try the next route |
| A review, QA or approval step fails partway and changed only its own report | Run it again on the next route |
| Any other step fails partway | Pause, because files may have changed |
| Valid `fail` or `blocked` result | Accept it. Never try another model for a better answer |
| Error not recognized | Pause |

"Before any work" means the launcher recognizes the error and the CLI reports no output tokens. Anything less clear counts as partway. Each route is tried once per step. Each launcher recognizes its own CLI's errors, tested against saved real output.

### Recording who did the work

A new table, `step_runs`, gets one row each time a worker starts: entity, step, route, reported model and result. `work_sessions` can't hold this. It has one row per claim, and one `shark run` can take several steps under one claim. Sprint analytics also reads it, so extra rows would change those numbers.

Claude's JSON output names the model it used, but no launcher reads that yet, so it is part of this work. Codex and agy output doesn't name the model. For them Shark records the model it asked for.

### Independence

- `independent_of` names the steps that produced the work. A route is dropped if its model did any of that work, including rework.
- Shark looks at the entity and everything under it. Feature approval checks every task's development. Epic integration review checks every feature.
- Models are compared by family, so `claude:opus` and `agy:claude-opus-5-5` count as the same model.
- If every route is dropped, the step pauses and says why. The owner can go ahead with `--route <route> --allow-same-model "<reason>"`, and the reason is recorded.
- If the author's model is unknown, the review runs and the result says independence was not verified.
- Old workflow copies have no `independent_of`, so they get routing but no independence check until they are updated.

With the shipped models:

| Review step | Model | Checks work from | Independent today? |
|---|---|---|---|
| feature task review | opus | test planning, task generation (sonnet) | Yes |
| **feature code review** | **sonnet** | **task development (sonnet)** | **No** |
| feature approval | opus | task development (sonnet) | Yes |
| bug and change code review | opus | development (sonnet) | Yes |
| epic feature review | opus | decomposition (sonnet) | Yes |
| epic integration review | opus | task development (sonnet) | Yes |

QA steps are left out. They run on Sonnet like development, and they mostly run checks rather than judge the code.

### Rider

`shark next --json` returns the launcher, model and class.

- **Another CLI:** Rider runs `shark run --once`, which makes its own claim. Rider must not already hold one.
- **The host's own CLI:** Rider uses a native subagent and claims with `--route`, passing the route `shark next` returned. That records the worker's model, not the host's. Shark is trusting that report.
- **A native subagent runs out of quota:** Shark can't see this, so Rider applies the fallback table and passes the next route with `--route`.

This replaces the hand-written host rule and Codex fallback steps from CC-055.

## What we take from E41

E41 was cancelled on 2026-12-21 and is archived at `archive/E41-c2099442`. The need was real. The branch changed 312 files under `internal/` and `cmd/` and added about 51,000 lines there, tests included.

| E41 idea | Here |
|---|---|
| Profiles that map intent to models | Kept, as one block in the config file we already have |
| One resolver for every caller | Kept |
| A project list replaces, never merges | Kept |
| Fall back only when no work can be lost | Kept, without the attempt journal |
| Reviewer is a different model, aliases included | Kept, using one small table |
| Preview the route | Kept, one command |
| Instruction level per model class | Moved to E07-F47 |
| Routing by declared step complexity | Replaced by the step's class |
| Separate versioned routing files, catalogs and digests | Dropped |
| Signed receipts for work done inside a host | Dropped. We trust the claim |
| Durable attempt journal and recovery states | Dropped. `step_runs` is a log, and uncertain work pauses |
| Copilot launcher, benchmark profile migration | Dropped until needed |

If a task needs storage beyond `step_runs`, a signature scheme or a new state machine, stop and ask the owner.

## Acceptance

| # | Check |
|---|---|
| 1 | With no `routing` block, every shipped step picks the same model as before, except feature code review if decision 2 changes it |
| 2 | Changing one class list moves every step in that class, with no workflow edit |
| 3 | A `steps` entry overrides a pin in an old workflow copy |
| 4 | `shark next`, `shark run` and `shark admin routes` pick the same route for the same step |
| 5 | Two real steps run through agy, one for each result format, and both advance the workflow |
| 6 | With the first CLI out of quota, the next route runs and the record names both |
| 7 | A development step that fails partway pauses and starts no second model |
| 8 | A `fail` verdict never triggers another route |
| 9 | Opus writes the code, so approval skips `claude:opus` and `agy:claude-opus-5-5` |
| 10 | With no independent route left, approval pauses and names the reason. The owner override runs it and is recorded |
| 11 | A Sonnet subagent started by an Opus host is recorded as Sonnet |

## Delivery

1. **Route:** classes, config, resolver, agy launcher, `shark admin routes`, Rider, `step_runs`, and fallback before work starts. Checks 1-6, 8 and 11. This is a schema change (a new migration).
2. **Trust:** independence, the override, and rerunning a failed review. Checks 7, 9 and 10.

Size L. It stays one feature because both parts share the resolver, and it ships as two pull requests. CC-055 merges first.

## Split review

Reviewed during assessment (`size: L`, 5 points; likely 6–8 tasks across two sequential delivery phases per council ruling `R-2026-12-28-03`).

**Decision: Keep whole as one feature (`E07-F46`) with explicit two-phase delivery checkpoints.**

Why it stays whole:
- Phase 1 (**Route**: `internal/modelclass`, `.sharkconfig.json` `routing` block, single route resolver across `shark next` / `shark run` / `shark admin routes`, `.model_class` + `isAgy` template seam for `E07-F47`, `agy` dispatcher, schema `37 -> 38` `step_runs` migration, pre-work fallback, and host-portable Rider `--route` support) and Phase 2 (**Trust**: `independent_of` YAML declarations, batched `step_runs` hierarchy query, model-family matching with `2A-degrade` single-route warning vs multi-route/`--route` strict enforcement, `--allow-same-model "<reason>"`, and partway review/QA/approval reruns) share one route-resolution contract and one `step_runs` schema (`R-2026-12-21-01`, `R-2026-12-28-03`).
- Splitting Phase 2 into a separate feature would split the resolver and `step_runs` contract mid-design right after `E41` was cancelled to eliminate cross-feature ceremony, while keeping them together still fits comfortably inside the 2–8 task guardrail.
- Adjacent capabilities with standalone user value are already split into sibling features: `E07-F47` (instruction level per model class) and `E07-F48` (`shark admin rider` distribution).

Checkpoints:
1. **Checkpoint 1 — Route (Phase 1 / PR 1):** `internal/modelclass` leaf package, schema `37 -> 38` (`step_runs` with fresh-vs-upgraded parity), config + single route resolver + `.model_class`/`isAgy` template seam, `agy` launcher + Claude reported-model/token envelope parsing + pre-work fallback, `shark admin routes` + `--route` flag + Rider `--route` wiring. Verified by hermetic checks 1–6, 8, and 11 before starting Phase 2.
2. **Checkpoint 2 — Trust (Phase 2 / PR 2):** `independent_of` workflow YAML metadata, single batched SQL hierarchy query on `step_runs` (`TD-299`), model-family independence filtering (`2A-degrade` on stock single-route, strict on multi-route or colliding `--route`), `--allow-same-model "<reason>"` override persistence, and partway review/QA/approval reruns vs non-review partway pause. Verified by hermetic checks 7, 9, 10, and F7 additions.

## Owner decisions

1. **Which agy models go in each class?** agy offers Gemini Neon, Carbon, Helium and Hydrogen. I have no evidence for ranking them, so agy stays out of the classes until you choose.
2. **Should feature code review move from Sonnet to Opus?** Recommended: yes. Sonnet writes the code and reviews it today, while bug and change code reviews already use Opus. It costs more per review. If you keep Sonnet, the step gets no independence check.
3. **How different must a reviewer be?** Recommended: a different model, so Opus can review Sonnet's code. Requiring a different maker is stricter, but it would send reviews of Claude's code to Codex or agy and undo Claude-first.
4. **Which model builds by default?** Recommended: keep Sonnet in the shipped workflow, and set agy per project under `steps`.
