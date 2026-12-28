# /shark-rider plan-sprint — Sprint planning

Scope a sprint by surfacing backlog entities, proposing assignments grouped by
feature and agent type, and confirming additions — without starting the sprint. A council ruling that names
the sprint and its scope counts as confirmation for the items it names.

Usage: `/shark-rider plan-sprint S### [--mode=interactive|auto] [--max-add=N]`

- `--mode=auto` — greedy-fill proposal with one confirmation gate
- `--mode=interactive` — (default) item-by-item confirmation per feature group
- `--max-add=N` — cap total entities added this session

## Procedure

1. Retrieve and follow `sprint-planning` from the bundled `shark-data` skill (`shark skill get sprint-planning` and `shark skill get sprint-planning workflows/plan-sprint.md`), passing any remaining arguments through.
