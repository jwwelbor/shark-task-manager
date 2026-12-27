# /shark-rider run-sprint — Solo sprint execution

Solo sequential pull-loop: repeatedly calls the sprint-scoped `shark plan S###`
selector, delegates each entity to `/shark-rider run`, and prompts before closing
unless a council ruling already names the close.

Usage: `/shark-rider run-sprint S### [--agent=TYPE] [--max-iterations=N] [--carryover=VALUE]`

- `--agent=TYPE` — pull only entities for a specific agent type
- `--max-iterations=N` — cap the loop at N iterations (default 50)
- `--carryover=VALUE` — pass to `shark sprint close` if the user confirms close; a council ruling supplies its own

## Procedure

1. Retrieve and follow `sprint-execution` from the bundled `shark-data` skill (`shark skill get sprint-execution` and `shark skill get sprint-execution workflows/run-sprint.md`) for the **solo (`/shark-rider run-sprint`)** workflow, passing any remaining arguments through.

## Notes

- For team topology mode, use `/shark-rider run-sprint-team`.
- A sprint in `planning` status is started automatically under the standing
  authorization recorded in the workflow.
