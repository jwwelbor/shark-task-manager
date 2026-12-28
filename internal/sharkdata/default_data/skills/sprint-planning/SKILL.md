---
name: sprint-planning
display_name: Sprint Planning
description: Mode-aware sprint scoping skill that walks an orchestrator or human through planning a sprint by reading shark sprint plan and readiness data, proposing entity assignments, and confirming changes. Never starts the sprint — that is a separate step, taken by the user through /shark-rider run-sprint or under a council ruling.
---

# Sprint Planning

## What This Is

A **mode-aware sprint scoping harness**. It reads the sprint's goal, cross-checks open tech-debt for landmines under that scope (a Rider-side relevance judgment — see Step 1.5, not a shark-computed field), reads `shark sprint plan` once, surfaces backlog entities grouped by feature and agent type, and walks through assignment confirmation — either item-by-item (interactive mode) or with a single greedy-fill proposal (auto mode). When done, it reports the readiness-score delta and suggests `/shark-rider run-sprint` as the next step. It does NOT call `shark sprint start`.

```
shark get {S###} --json → tech-debt landmine cross-check (Rider-side judgment, confirm) →
shark sprint plan {S###} --json → surface backlog → confirm assignments →
shark sprint readiness {S###} --json → report delta
```

It does NOT decide which sprint strategy to use. It reads capacity and readiness from shark, proposes based on that data, and requires explicit user confirmation before any `shark sprint add` call. A council ruling that names the sprint and its scope counts as that confirmation for the items it names.

## Command

```
/shark-rider plan-sprint S###                       # Interactive mode (default)
/shark-rider plan-sprint S###  --mode=auto          # Greedy-fill with single confirmation
/shark-rider plan-sprint S###  --mode=interactive   # Explicit interactive (same as default)
/shark-rider plan-sprint S###  --max-add=N          # Limit total entities added this session
```

**Read `workflows/plan-sprint.md`** to get the full step-by-step workflow procedure.

## Modes

- **interactive** (default) — surfaces each backlog group (by feature, then standalones), asks which items to add, calls `shark sprint add` only after explicit per-item or per-group confirmation.
- **auto** — greedily selects backlog entities up to capacity per agent type, sorted by priority descending then size ascending, proposes the full plan, asks for ONE final confirmation before calling `shark sprint add` for each selected entity.

## JSON Handling

- All shark calls use `--json` or `--field`
- Never truncate output with `head`, `tail`, or `grep`
- Sprint plan JSON includes backlog list, capacity per agent type, and readiness score
