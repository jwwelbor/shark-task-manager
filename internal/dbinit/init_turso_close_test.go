package dbinit

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
)

type fakeTursoNoProvider struct {
	db.Database
	closeCalls int
}

func (f *fakeTursoNoProvider) Connect(context.Context, string) error { return nil }
func (f *fakeTursoNoProvider) Ping(context.Context) error            { return nil }
func (f *fakeTursoNoProvider) DriverName() string                    { return "fake-turso" }
func (f *fakeTursoNoProvider) Close() error                          { f.closeCalls++; return nil }

type fakeTursoWithSQL struct {
	fakeTursoNoProvider
	sqlDB  *sql.DB
	sqlErr error
}

func (f *fakeTursoWithSQL) GetSQLDB() (*sql.DB, error) {
	return f.sqlDB, f.sqlErr
}

func TestInit_RejectsEmbeddedReplica(t *testing.T) {
	cases := []struct {
		name    string
		backend string
		url     string
		dbPath  string
	}{
		{name: "turso with dbPath unset", backend: "turso", url: "libsql://example.turso.io"},
		{name: "turso with dbPath set", backend: "turso", url: "libsql://example.turso.io", dbPath: "override.db"},
		{name: "empty backend", backend: "", url: "local.db"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearDBEnv(t)
			t.Setenv("TURSO_AUTH_TOKEN", "")
			dir := t.TempDir()
			writeConfig(t, dir, map[string]interface{}{
				"database": map[string]interface{}{
					"backend":          tc.backend,
					"url":              tc.url,
					"embedded_replica": true,
				},
			})

			opts := Options{ProjectRoot: dir}
			if tc.dbPath != "" {
				opts.DBPath = filepath.Join(dir, tc.dbPath)
			}
			_, err := Init(context.Background(), opts)
			if err == nil {
				t.Fatal("expected embedded_replica rejection error, got nil")
			}
			if !strings.Contains(err.Error(), "embedded_replica") {
				t.Fatalf("error %q should mention embedded_replica", err.Error())
			}
		})
	}
}

func assertRedactedInitError(t *testing.T, err error, secret string, wantRedact bool) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	msg := err.Error()
	if strings.Contains(msg, secret) {
		t.Fatalf("error leaked secret token: %q", msg)
	}
	if wantRedact && !strings.Contains(msg, "[REDACTED]") {
		t.Fatalf("error %q should contain [REDACTED]", msg)
	}
}

func TestInit_RedactsAuthToken(t *testing.T) {
	const secret = "SECRETTOK"
	cases := []struct {
		name       string
		backend    string
		url        string
		envToken   string
		tokenFile  string
		wantRedact bool
	}{
		{"malformed turso URL with env token", "turso", "libsql://exa mple.io", secret, "", true},
		{"malformed turso URL with bearer env token", "turso", "libsql://exa mple.io", "Bearer " + secret, "", true},
		{"sqlite backend with libsql URL", "sqlite", "libsql://h.example?authToken=" + secret, "", "", true},
		{"sqlite backend with jwt URL", "sqlite", "libsql://h.example?jwt=" + secret, "", "", true},
		{"turso backend with http URL", "turso", "http://h.example?authToken=" + secret, "", "", true},
		{"turso backend with http jwt URL", "turso", "http://h.example?jwt=" + secret, "", "", true},
		{"sqlite backend with http URL in initLocal", "sqlite", "http://h.example?authToken=" + secret, "", "", true},
		{"turso inline non-eyJ auth_token_file", "turso", "libsql://h.example", "", " " + secret, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearDBEnv(t)
			t.Setenv("TURSO_AUTH_TOKEN", tc.envToken)
			dir := t.TempDir()
			writeConfig(t, dir, map[string]interface{}{
				"database": map[string]interface{}{
					"backend":         tc.backend,
					"url":             tc.url,
					"auth_token_file": tc.tokenFile,
				},
			})
			_, err := Init(context.Background(), Options{ProjectRoot: dir})
			assertRedactedInitError(t, err, secret, tc.wantRedact)
		})
	}
}

func TestInit_FallbackOnMalformedConfig(t *testing.T) {
	clearDBEnv(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".sharkconfig.json")
	if err := os.WriteFile(cfgPath, []byte("{invalid json"), 0o644); err != nil {
		t.Fatalf("write malformed config: %v", err)
	}
	repoDB, err := Init(context.Background(), Options{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("expected fallback local DB on malformed config, got error: %v", err)
	}
	t.Cleanup(func() { _ = repoDB.Close() })
	if _, statErr := os.Stat(filepath.Join(dir, "shark-tasks.db")); statErr != nil {
		t.Fatalf("expected local fallback shark-tasks.db to be created: %v", statErr)
	}
}

func TestInitLocal_BackupErrorRedactsToken(t *testing.T) {
	const secret = "SECRETTOK"
	clearDBEnv(t)
	dir := t.TempDir()
	dbDir := filepath.Join(dir, "dbdir?authToken="+secret)
	if err := os.Mkdir(dbDir, 0o755); err != nil {
		t.Fatalf("mkdir fake db dir: %v", err)
	}
	writeConfig(t, dir, map[string]interface{}{
		"backups": true,
		"database": map[string]interface{}{
			"backend": "sqlite",
			"url":     dbDir,
		},
	})
	_, err := Init(context.Background(), Options{ProjectRoot: dir})
	assertRedactedInitError(t, err, secret, true)
}

func runInitTursoExpectClose(t *testing.T, driver db.Database, closeCalls *int) {
	t.Helper()
	t.Cleanup(db.RegisterDefaultDrivers)
	db.RegisterDriver("turso", func() db.Database { return driver })
	_, err := initTurso(context.Background(), db.DatabaseConfig{Backend: "turso", URL: "libsql://fake.example"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if *closeCalls != 1 {
		t.Fatalf("Close() calls = %d, want 1", *closeCalls)
	}
}

func TestInitTurso_CloseOnPostInitFailures(t *testing.T) {
	t.Run("driver does not implement sqlDBProvider", func(t *testing.T) {
		fake := &fakeTursoNoProvider{}
		runInitTursoExpectClose(t, fake, &fake.closeCalls)
	})
	t.Run("GetSQLDB returns error", func(t *testing.T) {
		fake := &fakeTursoWithSQL{sqlErr: errors.New("boom")}
		runInitTursoExpectClose(t, fake, &fake.closeCalls)
	})
	t.Run("applyTursoSchema fails", func(t *testing.T) {
		closedDB, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatalf("open sqlite memory db: %v", err)
		}
		_ = closedDB.Close()
		fake := &fakeTursoWithSQL{sqlDB: closedDB}
		runInitTursoExpectClose(t, fake, &fake.closeCalls)
	})
}
