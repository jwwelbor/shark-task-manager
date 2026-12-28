# Use the council memory layout

## Goal

Use `docs/council/` to retain the bounded decisions and handoffs that a
refreshed Shark Attack worker needs. This directory stores project memory; it
does not replace Shark workflow, claim, or status authority.

## Layout

```text
docs/council/
├── decisions/       Bounded execution decisions
├── handoffs/        Scoped next-step records
├── escalations/     Older escalation records
└── inbox/<member-id>/  Short-lived actionable messages
```

The committed `.gitkeep` files preserve the directory layout. Create member
inboxes from the stable member IDs in the Shark Attack roster.

## Create and acknowledge records

1. Write the decision or handoff before you acknowledge its inbox message.
2. Include the record ID, type, status, roles, root key, optional child key,
   evidence links, timestamps, and next action.
3. Keep messages in `inbox/<member-id>/` short-lived. Acknowledge or remove a
   message only after its durable result exists.
4. On a refreshed worker start, read decisions, handoffs, unresolved
   escalations, and that member's inbox. Use the bounded pointers and metadata
   to rebuild context.

## Retain private material safely

Keep shared decisions, handoffs, and resolution pointers available to the
project. If a council needs private local material, add only that material to
the project `.gitignore`. Do not commit credentials, access tokens, rendered
prompts, unrestricted worker output, absolute paths, or paths outside this
directory.

## Find and make rulings

Rulings don't live in this directory. `docs/product/direction.md` lists the
ones in force and links to the full record. A material question gets a Shark
Question and goes to the council, which rules or asks the client. Follow
`shark skill get shark-attack workflows/deliberate.md`. Escalation files
already here stay as history.
