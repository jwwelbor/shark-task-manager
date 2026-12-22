package db

import "database/sql"

// configureConnectionPool sets sql.DB connection pool parameters optimized for SQLite.
//
// SQLite's WAL (Write-Ahead Logging) mode allows concurrent readers but serializes
// writers. The pool is configured to:
//
//   - Bound the number of open connections so the pool does not grow unboundedly
//     during bursts (e.g., parallel test runs or concurrent HTTP requests).
//   - Keep idle connections warm so that successive CLI invocations within the
//     same process do not pay the cost of reopening the file and re-applying
//     PRAGMAs (foreign_keys, journal_mode, etc.).
//   - Avoid connection recycling because SQLite file handles are cheap to hold
//     open and expensive to recreate (each new physical connection must have its
//     PRAGMAs re-applied to inherit the same settings).
//
// Settings:
//   - MaxOpenConns(25): caps concurrent connections; SQLite's busy_timeout (5 s)
//     serialises writers when the file lock is contended, so multiple open
//     connections are safe under WAL mode and necessary when service code opens
//     a transaction and then issues additional queries on the same *sql.DB.
//   - MaxIdleConns(25): retain all open connections in the idle pool so none are
//     discarded between consecutive queries.
//   - ConnMaxLifetime(0): connections are never recycled by age.
//   - ConnMaxIdleTime(0): idle connections are never evicted from the pool.
func configureConnectionPool(db *sql.DB) {
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(25)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
}
