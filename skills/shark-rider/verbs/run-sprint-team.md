# /shark-rider run-sprint-team — Team sprint topology alias

Run the active sprint through the canonical team topology.

Usage: `/shark-rider run-sprint-team S###`

## Procedure

1. Validate the `S###` key, then retrieve and follow
   `shark skill get sprint-execution workflows/run-sprint-team.md`. That workflow reads
   the live sprint and allows delegation only from its configured
   execution-phase status. It starts a planned sprint only under a council
   ruling that names it.

2. After that preflight succeeds, delegate to:

   ```
   /shark-rider run-agent-team --sprint S###
   ```

3. Report the resulting terminal or paused state. After the run,
   close the sprint only under a council ruling that names its close, on the
   conditions in the shark-attack council's "Sprint authority"; otherwise ask
   the owner.

## Result

The team path uses the active backlog and the topology adapter. It does not
group entities by feature, create nested teams, or replace the solo
`/shark-rider run-sprint` workflow.
