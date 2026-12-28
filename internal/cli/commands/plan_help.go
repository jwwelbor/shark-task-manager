// Help text and operator prompt for `shark plan`.

package commands

const planCommandHelp = `With no entity key, select the next eligible epic. Return one epic
normally, or an epic-only parallel candidate list when equally ranked roots
are ready. Bare plan never resolves features or tasks and never assembles a
worker prompt.

With an entity key, evaluate only that entity and one hierarchy edge. An epic
at a cascade step selects feature(s); a feature at a cascade step selects
task(s). The command never skips from an epic directly to tasks. A leaf entity
or a parent at its own agent step returns that entity's prompt in the shape
'shark next' uses. Keyed and collection plans preview automatic status hops
without writing them, so a returned prompt is a preview: take the dispatch from
'shark next <entity-key> --json' before claiming. Keyed plan resolves a parking
return from history and stops if the virtual route repeats a status.

Collection roots select non-terminal, unclaimed standalone work by stored
priority tier:
  bugs         severity: critical, high, medium, low
  change-cards numeric priority: lower numbers first
  tech-debt    severity: critical, high, medium, low

Tied candidate lists in every mode are capped by .sharkconfig.json
max_parallel_items. The default is 5.

'shark plan' never claims, heartbeats, releases, or spawns an agent.
Selection responses carry no worker prompt and cannot be claimed directly —
re-invoke 'shark plan' or 'shark next' with the selected child key to
continue. 'shark next <entity-key>' remains the canonical keyed dispatch API
used by the claim/execute/advance/release loop.

Bare epic-selection JSON shape:
  {
    "mode":             "portfolio_selection",
    "action":           "select_epic" | "parallel_candidates" | "pause",
    "selection_reason": "dependency_order" | "roadmap_order" | "priority" | "parallel_tie",
    "entity":           {"entity_key": "E07", "entity_type": "epic", ...},
    "entities":         [{"entity_key": "E07", "entity_type": "epic", ...}]
  }

Keyed hierarchy-selection JSON shape:
  {
    "mode":             "hierarchy_selection",
    "action":           "select_feature" | "select_task" | "parallel_candidates",
    "root_key":         "<requested parent key>",
    "root_type":        "epic" | "feature",
    "selection_reason": "execution_order" | "priority" | "repository_order" | "parallel_tie",
    "entity":           {"entity_key": "<direct child>", ...},
    "entities":         [{"entity_key": "<direct child>", ...}]
  }

Standalone parallel-dispatch JSON shape:
  {
    "action":             "parallel_dispatch",
    "root_key":           "<collection>",
    "root_type":          "<entity type>",
    "parallel_execution": "available",
    "entities":           [<previews of keyed dispatch responses>],
    "prompt":             "<parallel execution guidance>"
  }

Examples:
  shark plan                           # Select the next epic root
  shark plan bugs                      # Highest-severity claimable bug tier
  shark plan change-cards              # Highest-priority claimable change-card tier
  shark plan tech-debt                 # Highest-severity claimable tech-debt tier
  shark plan E07                       # Direct feature(s) beneath the epic
  shark plan E07-F01                   # Direct task(s) beneath the feature
  shark plan E07-F01-001              # Rendered dispatch for a leaf task

Errors:
  - Unknown entity key  → exit 1
  - Entity in a state with no orchestrator action → action="pause" (not error)
	  - Internal failure rendering the prompt → exit 2 with stderr context`
