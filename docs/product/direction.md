# Standing direction

Rulings in force. Read this before you choose, scope or design work.
Only the client overturns a client ruling.

| ID | Ruling | By | Applies to | Reopens when | Record |
|---|---|---|---|---|---|
| R-2026-12-20-01 | Treat `shark-tasks.db` as single source of truth (never delete) and verify architecture directly from source code rather than stale `docs/architecture/` (carve-out: `docs/architecture/tech-stack.md` `## Quality Gate` refreshed 2026-12-28 and test-pinned `docs/architecture/coding-standards.md` `## Quality Limits`) | client | repo-wide | `docs/architecture/` is refreshed and verified against code | [record](progress.md#constraints-register) |
| R-2026-12-21-01 | Simplify contracts onto SQLite/Turso and Git truth; reject filesystem sidecars, shadow state machines, and ceremony bloat (`E41` cancelled, `TD-278`/`TD-279`) | client | `internal/*`, `skills/*`, `E07-F46..F48` | Never (core engineering constraint unless client overturns) | [record](progress.md#decision-log) |
| R-2026-12-28-01 | Execute 9-item (15-pt) Bug Sprint `S008` (`B138`, `B136`, `B129`, `B141`, `B131`, `B134`, `B135`, `B140`, `B137`) using minimal skill/bundle-first `shark-attack` fixes (no new `scrum-master` persona, no bare `shark plan` or multi-sprint Go redesign, `antigravity.md` kept in `E38-F10`) and surgical Go fixes (`root.go` DB-panic JSON guard, `plan.go:505` read-only `planOverlay`, `NoteService` short task keys, Viewer `EntityTypeIdea`, `sprint close` `ErrNotFound` message); close `B122`/`B123`/`B125`, route `B139` UX docs to `CC-061`, park `S006`, and defer `B120`/`B121` to `E07-F46` | council | `S008`, `S006`, `B120..B141`, `CC-061` | `S008` closes, installed Antigravity CLI evidence is captured (`E38-F10`), or view-matched `align-plan.md` fails in field runs | [record](progress.md#r-2026-12-28-01) |
