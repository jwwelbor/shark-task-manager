package dbinit

import (
	"context"
	"database/sql"
	"errors"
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
		wantRedact bool
	}{
		{"malformed turso URL with env token", "turso", "libsql://exa mple.io", secret, true},
		{"sqlite backend with libsql URL", "sqlite", "libsql://h.example?authToken=" + secret, "", true},
		{"turso backend with http URL", "turso", "http://h.example?authToken=" + secret, "", true},
		{"sqlite backend with http URL in initLocal", "sqlite", "http://h.example?authToken=" + secret, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearDBEnv(t)
			t.Setenv("TURSO_AUTH_TOKEN", tc.envToken)
			dir := t.TempDir()
			writeConfig(t, dir, map[string]interface{}{
				"database": map[string]interface{}{"backend": tc.backend, "url": tc.url},
			})
			_, err := Init(context.Background(), Options{ProjectRoot: dir})
			assertRedactedInitError(t, err, secret, tc.wantRedact)
		})
	}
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
