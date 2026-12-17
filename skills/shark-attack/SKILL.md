---
name: shark-attack
description: Chair-led, evidence-based team protocol for Shark work without adding a runtime, workflow engine, or claim store.
---

# Shark Attack

Canonical Shark Attack instructions live in the bundled `shark-data` skill (`internal/sharkdata/default_data/skills/shark-attack/`). Load them with `shark`:

- Entrypoint: `shark skill get shark-attack`
- Sub-documents (e.g. `context/operating-model.md`, `workflows/parallel-team.md`, `providers/claude-code.md`): `shark skill get shark-attack <subpath>`

Do not maintain duplicate files under `skills/shark-attack/`.
