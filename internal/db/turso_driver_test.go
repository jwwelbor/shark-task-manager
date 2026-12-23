package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// TestTursoDriver_Interface verifies TursoDriver implements Database interface
func TestTursoDriver_Interface(t *testing.T) {
	var _ Database = (*TursoDriver)(nil) // Compile-time check
}

// TestTursoDriver_NewDriver tests creating a new Turso driver instance
func TestTursoDriver_NewDriver(t *testing.T) {
	driver := NewTursoDriver()
	if driver == nil {
		t.Fatal("NewTursoDriver returned nil")
	}
	if driver.DriverName() != "libsql" {
		t.Errorf("Expected driver name 'libsql', got %q", driver.DriverName())
	}
}

// TestTursoDriver_Connect tests connection to Turso (requires credentials)
func TestTursoDriver_Connect(t *testing.T) {
	// Skip if no credentials available
	dbURL := os.Getenv("TURSO_DATABASE_URL")
	authToken := os.Getenv("TURSO_AUTH_TOKEN")

	if dbURL == "" || authToken == "" {
		t.Skip("Skipping Turso connection test: TURSO_DATABASE_URL or TURSO_AUTH_TOKEN not set")
	}

	ctx := context.Background()
	driver := NewTursoDriver()
	defer driver.Close()

	// Build connection string
	dsn := BuildTursoConnectionString(dbURL, authToken)

	// Connect
	err := driver.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("Failed to connect to Turso: %v", err)
	}

	// Verify connection
	if err := driver.Ping(ctx); err != nil {
		t.Errorf("Ping failed: %v", err)
	}
}

func connectConfiguredTursoForTest(t *testing.T) (context.Context, *TursoDriver) {
	t.Helper()
	dbURL := os.Getenv("TURSO_DATABASE_URL")
	authToken := os.Getenv("TURSO_AUTH_TOKEN")
	if dbURL == "" || authToken == "" {
		t.Skip("Skipping Turso test: credentials not set")
	}
	ctx := context.Background()
	driver := NewTursoDriver()
	t.Cleanup(func() { _ = driver.Close() })
	if err := driver.Connect(ctx, BuildTursoConnectionString(dbURL, authToken)); err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	return ctx, driver
}

func mustTursoExec(t *testing.T, ctx context.Context, driver *TursoDriver, query string, args ...interface{}) Result {
	t.Helper()
	res, err := driver.Exec(ctx, query, args...)
	if err != nil {
		t.Fatalf("Exec %q failed: %v", query, err)
	}
	return res
}

func assertTursoCount(t *testing.T, ctx context.Context, driver *TursoDriver, query string, want int, label string) {
	t.Helper()
	var count int
	if err := driver.QueryRow(ctx, query).Scan(&count); err != nil {
		t.Fatalf("Failed to count (%s): %v", label, err)
	}
	if count != want {
		t.Errorf("Expected %d row(s) after %s, got %d", want, label, count)
	}
}

// TestTursoDriver_BasicOperations tests basic CRUD operations (requires credentials)
func TestTursoDriver_BasicOperations(t *testing.T) {
	ctx, driver := connectConfiguredTursoForTest(t)
	mustTursoExec(t, ctx, driver, `CREATE TABLE IF NOT EXISTS test_turso (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`)
	mustTursoExec(t, ctx, driver, "DELETE FROM test_turso")
	result := mustTursoExec(t, ctx, driver, "INSERT INTO test_turso (id, name) VALUES (?, ?)", 1, "Test Item")

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		t.Errorf("Failed to get RowsAffected: %v", err)
	}
	if rowsAffected != 1 {
		t.Errorf("Expected 1 row affected, got %d", rowsAffected)
	}

	var name string
	if err := driver.QueryRow(ctx, "SELECT name FROM test_turso WHERE id = ?", 1).Scan(&name); err != nil {
		t.Fatalf("Failed to scan row: %v", err)
	}
	if name != "Test Item" {
		t.Errorf("Expected name 'Test Item', got %q", name)
	}
	if _, err := driver.Exec(ctx, "DROP TABLE test_turso"); err != nil {
		t.Logf("Warning: failed to drop test table: %v", err)
	}
}

// TestTursoDriver_Transactions tests transaction support (requires credentials)
func TestTursoDriver_Transactions(t *testing.T) {
	ctx, driver := connectConfiguredTursoForTest(t)
	mustTursoExec(t, ctx, driver, `CREATE TABLE IF NOT EXISTS test_tx (id INTEGER PRIMARY KEY, value TEXT)`)
	t.Cleanup(func() { _, _ = driver.Exec(ctx, "DROP TABLE test_tx") })
	mustTursoExec(t, ctx, driver, "DELETE FROM test_tx")

	tx, err := driver.Begin(ctx)
	if err != nil {
		t.Fatalf("Failed to begin transaction: %v", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO test_tx (id, value) VALUES (?, ?)", 1, "committed"); err != nil {
		_ = tx.Rollback()
		t.Fatalf("Failed to insert in transaction: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Failed to commit: %v", err)
	}
	assertTursoCount(t, ctx, driver, "SELECT COUNT(*) FROM test_tx", 1, "commit")

	tx2, err := driver.Begin(ctx)
	if err != nil {
		t.Fatalf("Failed to begin second transaction: %v", err)
	}
	if _, err := tx2.Exec(ctx, "INSERT INTO test_tx (id, value) VALUES (?, ?)", 2, "rolled_back"); err != nil {
		_ = tx2.Rollback()
		t.Fatalf("Failed to insert in second transaction: %v", err)
	}
	if err := tx2.Rollback(); err != nil {
		t.Fatalf("Failed to rollback: %v", err)
	}
	assertTursoCount(t, ctx, driver, "SELECT COUNT(*) FROM test_tx", 1, "rollback")
}

// TestBuildTursoConnectionString tests DSN builder
func TestBuildTursoConnectionString(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		token    string
		expected string
	}{
		{
			name:     "libsql URL with token",
			url:      "libsql://db.turso.io",
			token:    "test-token",
			expected: "libsql://db.turso.io?authToken=test-token",
		},
		{
			name:     "https URL with token",
			url:      "https://db.turso.io",
			token:    "test-token",
			expected: "https://db.turso.io?authToken=test-token",
		},
		{
			name:     "URL with query params",
			url:      "libsql://db.turso.io?foo=bar",
			token:    "test-token",
			expected: "libsql://db.turso.io?foo=bar&authToken=test-token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := BuildTursoConnectionString(tt.url, tt.token)
			if result != tt.expected {
				t.Errorf("BuildTursoConnectionString(%q, %q) = %q, want %q",
					tt.url, tt.token, result, tt.expected)
			}
		})
	}
}

func TestTursoPoolConstants(t *testing.T) {
	if TursoMaxOpenConns != 10 {
		t.Errorf("TursoMaxOpenConns = %d, want 10", TursoMaxOpenConns)
	}
	if TursoMaxIdleConns != 5 {
		t.Errorf("TursoMaxIdleConns = %d, want 5", TursoMaxIdleConns)
	}
	if TursoConnMaxLifetime != 5*time.Minute {
		t.Errorf("TursoConnMaxLifetime = %v, want 5m", TursoConnMaxLifetime)
	}
	if TursoConnMaxIdleTime != 1*time.Minute {
		t.Errorf("TursoConnMaxIdleTime = %v, want 1m", TursoConnMaxIdleTime)
	}
}

func TestRedactDatabaseURL_AndError(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		secret string
	}{
		{"authToken param", "libsql://db.turso.io?authToken=SECRETTOK", "SECRETTOK"},
		{"auth_token param", "libsql://db.turso.io?auth_token=SECRETTOK", "SECRETTOK"},
		{"percent-encoded key", "libsql://db.turso.io?auth%54oken=SECRETTOK", "SECRETTOK"},
		{"percent-encoded value", "libsql://db.turso.io?authToken=SECRET%20TOK", "SECRET%20TOK"},
		{"malformed url space", "libsql://exa mple.io?authToken=SECRETTOK", "SECRETTOK"},
		{"malformed url bad port encoded key", "libsql://h:bad?auth%54oken=SECRETTOK", "SECRETTOK"},
		{"embedded error string", `parse "libsql://h:bad?auth%54oken=SECRETTOK": invalid port`, "SECRETTOK"},
		{"jwt param", "libsql://db.turso.io?jwt=SECRETTOK", "SECRETTOK"},
		{"encoded jwt param", "libsql://db.turso.io?j%77t=SECRETTOK", "SECRETTOK"},
		{"malformed url jwt", "libsql://h:bad?jwt=SECRETTOK", "SECRETTOK"},
		{"malformed url quoted token", `libsql://exa mple.io?authToken="SEC,RET;TOK"`, "TOK"},
		{"malformed url bearer token", "libsql://exa mple.io?authToken=Bearer SECRETTOK", "SECRETTOK"},
		{"standalone bearer header", "request failed: Authorization: Bearer SECRETTOK", "SECRETTOK"},
		{"url userinfo password", "libsql://user:SECRETTOK@db.turso.io", "SECRETTOK"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactDatabaseURL(tt.input)
			if strings.Contains(got, tt.secret) {
				t.Errorf("RedactDatabaseURL(%q) leaked %q: %q", tt.input, tt.secret, got)
			}
			if !strings.Contains(got, "[REDACTED]") {
				t.Errorf("RedactDatabaseURL(%q) missing [REDACTED]: %q", tt.input, got)
			}
		})
	}

	t.Run("nil error returns nil", func(t *testing.T) {
		if got := RedactAuthTokenInError(nil); got != nil {
			t.Errorf("expected nil, got %v", got)
		}
	})

	t.Run("clean error preserves errors.Is identity", func(t *testing.T) {
		sentinel := errors.New("connection refused")
		got := RedactAuthTokenInError(sentinel)
		if !errors.Is(got, sentinel) {
			t.Errorf("expected errors.Is(got, sentinel) to be true; got %v", got)
		}
	})
}

func TestTursoDriver_ConnectMalformedURLRedactsToken(t *testing.T) {
	tests := []struct {
		name   string
		dsn    string
		secret string
	}{
		{"space in host", "libsql://exa mple.io?authToken=SECRETTOK", "SECRETTOK"},
		{"bad port auth_token", "libsql://h:bad?auth_token=SECRETTOK", "SECRETTOK"},
		{"bad port encoded auth%54oken", "libsql://h:bad?auth%54oken=SECRETTOK", "SECRETTOK"},
		{"bad port jwt", "libsql://h:bad?jwt=SECRETTOK", "SECRETTOK"},
		{"bad port encoded j%77t", "libsql://h:bad?j%77t=SECRETTOK", "SECRETTOK"},
		{"space in host quoted token", `libsql://exa mple.io?authToken="SECRET TOK"`, "SECRET"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver := NewTursoDriver()
			t.Cleanup(func() { _ = driver.Close() })

			err := driver.Connect(context.Background(), tt.dsn)
			if err == nil {
				t.Fatalf("expected error connecting to malformed URL %q, got nil", tt.dsn)
			}
			if strings.Contains(err.Error(), tt.secret) {
				t.Errorf("Connect error leaked secret %q: %v", tt.secret, err)
			}
			if !strings.Contains(err.Error(), "[REDACTED]") {
				t.Errorf("Connect error missing [REDACTED]: %v", err)
			}
		})
	}
}
