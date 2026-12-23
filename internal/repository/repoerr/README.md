# Repository Error Contract (`repoerr`)

This package defines the shared error sentinels and portable classification helpers used across `internal/repository/*`.

## Canonical Contract

- **Sentinels:**
  - `ErrNotFound` — returned when a requested row does not exist (`errors.Is(err, repoerr.ErrNotFound)` or `repoerr.IsNotFound(err)`).
  - `ErrDatabaseFailure` — marks SQL, transaction, scan, and `rows.Err()` failures. The CLI intentionally maps `repoerr.ErrDatabaseFailure` to exit code `2` in `cmd/shark/main.go`.
  - `ErrConditionalWriteConflict` — marks optimistic conditional writes that matched zero rows due to concurrent state changes.
  - `ErrAmbiguousKey` — marks shorthand entity keys matching multiple rows.
- **Dual wrapping rule (cause preservation):** Wrap every non-`sql.ErrNoRows` SQL/scan/`rows.Err()` error with both the sentinel and underlying cause in the `%w` chain:
  ```go
  fmt.Errorf("operation context: %w: %w", repoerr.ErrDatabaseFailure, err)
  ```
  Validation errors, JSON decode errors, and domain conflict/in-use errors are **not** wrapped with `ErrDatabaseFailure`.
- **Turso/libsql portability for UNIQUE violations:** `IsSQLiteUniqueViolation(err)` intentionally stays string-based (`"UNIQUE constraint failed"` / `"constraint failed: UNIQUE"`). `modernc.org/sqlite` and libsql/Turso expose different, unexported driver error types, so `errors.As` cannot provide one shared contract across backends.

## Standardized Packages (E43-F04)

The six repository packages standardized onto `repoerr` in `E43-F04` are:

1. `internal/repository/document` — maps `sql.ErrNoRows` to `ErrNotFound`, handles unique-violation races via `IsSQLiteUniqueViolation`, and dual-wraps DB failures.
2. `internal/repository/entityrel` — uses `IsSQLiteUniqueViolation` in `createRelationship` while preserving `"already exists"` and the underlying cause, maps missing rows in deletes to `ErrNotFound`, and dual-wraps DB failures.
3. `internal/repository/note` — maps missing rows in `GetByID` and `Delete` to `ErrNotFound` and dual-wraps DB failures.
4. `internal/repository/tag` — defines `ErrTagNotFound` wrapping `repoerr.ErrNotFound` (matching both sentinels), uses `IsSQLiteUniqueViolation`, preserves `ErrTagInUse`/`ErrTagConflict`/`ErrEmptyTagIDs`, and dual-wraps DB failures.
5. `internal/repository/entityhistory` — maps `LatestStatusTx` `sql.ErrNoRows` to `ErrNotFound`, preserves `GetLastNonTerminalStatus` returning `("", false, nil)`, and dual-wraps DB failures.
6. `internal/repository/planhierarchy` — preserves `readLeafParent` returning `ParentFound: false, err: nil`, excludes `json.Unmarshal` dependency-decode errors from `ErrDatabaseFailure`, and dual-wraps DB failures.

## Intentional No-Row Semantics

- `worksession.GetActiveSessionByTaskID` returns raw `sql.ErrNoRows` for strict legacy callers.
- `entityhistory.GetLastNonTerminalStatus` returns `("", false, nil)` on `sql.ErrNoRows` (`AggregateMutationCoordinator.resolveReopenTargetTx` contract).
- `planhierarchy.readLeafParent` returns `Snapshot{Children: []Child{}}, nil` (`ParentFound: false`) on `sql.ErrNoRows` (`plan_hierarchy_service.go` contract).
- `templateenrich` returns a zero-valued `&config.TemplateEnrichmentData{}, nil` on `sql.ErrNoRows` (`I-04` contract).

## Exempt Packages (8)

| Package | Exemption Rationale |
|---|---|
| `templateenrich` | Intentional zero-struct no-row contract (`I-04`): returns `&config.TemplateEnrichmentData{}, nil` on `sql.ErrNoRows` and wraps query failures directly without `ErrDatabaseFailure`. |
| `entitydoc` | Polymorphic join-table repository using idempotent `INSERT OR IGNORE` / unlink semantics and local input validation errors rather than entity not-found sentinels. |
| `portfolio` | Set-oriented read-model query package returning empty snapshot slices with no single-row not-found or unique-constraint contract. |
| `search` | FTS5 query/index builder package returning empty result slices for blank or unmatched queries with no not-found or unique-constraint contract. |
| `advanceguard` | Replay-protection package using `ON CONFLICT DO NOTHING` and domain sentinel `models.ErrAdvanceGuardAlreadyConsumed` (`ErrAlreadyConsumed`) instead of `repoerr` sentinels. |
| `dbconn` | Low-level database connection and query-executor wrapper infrastructure beneath repositories; must not depend on repository error mapping. |
| `repoerr` | Defines the canonical error sentinels and helpers themselves. |
| `repoutil` | Shared key-lookup, ordering, and tracing utilities imported by repositories; contains no database query error mapping. |
