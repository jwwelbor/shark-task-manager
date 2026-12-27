---
name: shark-attack
description: Run a council of product manager, CX designer, architect and tech director that decides product direction, roadmap, feature priority, architecture approach, issues and open questions, records the ruling, keeps the Shark plan in line with it, and asks the client only when it matters. Also says what's next, and coordinates chair-led team delivery. Use for "shark attack council", "ask the council", "have the council decide or resolve", "what should we do next", and team runs of Shark work.
---

# Shark Attack

Canonical Shark Attack instructions live in the bundled `shark-data` skill (`internal/sharkdata/default_data/skills/shark-attack/`). Load them with `shark`:

- Entrypoint: `shark skill get shark-attack`
- Council, to resolve a question or decide direction, priority or architecture: `shark skill get shark-attack workflows/deliberate.md`
- Status and next step: `shark skill get shark-attack workflows/whats-next.md`
- Sub-documents (e.g. `context/operating-model.md`, `workflows/parallel-team.md`, `providers/claude-code.md`): `shark skill get shark-attack <subpath>`

If a council file isn't found, the project's bundle is older than this skill. Say so, and suggest upgrading Shark and then `shark admin upgrade` in projects that keep their own `shark-data/`. Don't improvise the procedure.

Do not maintain duplicate files under `skills/shark-attack/`.
