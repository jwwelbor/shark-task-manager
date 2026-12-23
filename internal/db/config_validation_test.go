package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type fakeDSNEchoDriver struct {
	connectErr error
	pingErr    error
	closeErr   error
}

func (f *fakeDSNEchoDriver) Connect(_ context.Context, _ string) error { return f.connectErr }
func (f *fakeDSNEchoDriver) Close() error                              { return f.closeErr }
func (f *fakeDSNEchoDriver) Ping(_ context.Context) error              { return f.pingErr }
func (f *fakeDSNEchoDriver) Query(_ context.Context, _ string, _ ...interface{}) (Rows, error) {
	return nil, errors.New("unused")
}
func (f *fakeDSNEchoDriver) QueryRow(_ context.Context, _ string, _ ...interface{}) Row {
	return nil
}
func (f *fakeDSNEchoDriver) Exec(_ context.Context, _ string, _ ...interface{}) (Result, error) {
	return nil, errors.New("unused")
}
func (f *fakeDSNEchoDriver) Begin(_ context.Context) (Tx, error) { return nil, errors.New("unused") }
func (f *fakeDSNEchoDriver) DriverName() string                  { return "fake-echo" }

func TestDatabaseConfigValidate_RejectsEmbeddedReplica(t *testing.T) {
	tests := []struct {
		name string
		cfg  DatabaseConfig
	}{
		{"local with url", DatabaseConfig{Backend: "local", URL: "./shark.db", EmbeddedReplica: true}},
		{"sqlite with url", DatabaseConfig{Backend: "sqlite", URL: "./shark.db", EmbeddedReplica: true}},
		{"turso with url", DatabaseConfig{Backend: "turso", URL: "libsql://db.turso.io", EmbeddedReplica: true}},
		{"empty backend with url", DatabaseConfig{Backend: "", URL: "./shark.db", EmbeddedReplica: true}},
		{"empty backend and empty url", DatabaseConfig{Backend: "", URL: "", EmbeddedReplica: true}},
		{"turso with empty url", DatabaseConfig{Backend: "turso", URL: "", EmbeddedReplica: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if err == nil {
				t.Fatalf("expected error for EmbeddedReplica=true, got nil")
			}
			if !strings.Contains(err.Error(), "embedded_replica") {
				t.Errorf("expected error mentioning embedded_replica, got: %v", err)
			}
		})
	}
}

func TestDetectBackendFromURL_MatchesDetectBackend(t *testing.T) {
	urls := []string{
		"libsql://shark-tasks.turso.io",
		"https://shark-tasks.turso.io",
		"http://shark-tasks.turso.io",
		"./shark-tasks.db",
		"/var/data/shark.db",
		"data/shark.db",
		"",
	}
	for _, raw := range urls {
		got := DetectBackendFromURL(raw)
		want := DetectBackend(raw)
		if got != want {
			t.Errorf("DetectBackendFromURL(%q) = %q, want DetectBackend = %q", raw, got, want)
		}
	}
}

func TestTC_F03_017_ValidateAndInitDatabaseRedaction(t *testing.T) {
	t.Cleanup(RegisterDefaultDrivers)
	const secret = "SECRETTOK"

	t.Run("validate sqlite with libsql url redacts token", func(t *testing.T) {
		assertRedactedError(t, (&DatabaseConfig{Backend: "sqlite", URL: "libsql://h.example?authToken=" + secret}).Validate(), secret)
	})
	t.Run("validate turso with http url redacts token", func(t *testing.T) {
		assertRedactedError(t, (&DatabaseConfig{Backend: "turso", URL: "http://h.example?authToken=" + secret}).Validate(), secret)
	})
	t.Run("initDatabase turso with http url redacts token", func(t *testing.T) {
		RegisterDefaultDrivers()
		_, err := InitDatabase(context.Background(), DatabaseConfig{Backend: "turso", URL: "http://h?authToken=" + secret})
		assertRedactedError(t, err, secret)
	})
	t.Run("initDatabase empty backend with http url omits secret", func(t *testing.T) {
		RegisterDefaultDrivers()
		_, err := InitDatabase(context.Background(), DatabaseConfig{Backend: "", URL: "http://h.example?authToken=" + secret})
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("expected non-nil error omitting %q, got: %v", secret, err)
		}
	})
	t.Run("initDatabase fake driver connect error redacts token", func(t *testing.T) {
		dsn := "http://h.example?authToken=" + secret
		RegisterDriver("sqlite", func() Database {
			return &fakeDSNEchoDriver{connectErr: fmt.Errorf("dial failed for %s", dsn)}
		})
		_, err := InitDatabase(context.Background(), DatabaseConfig{Backend: "", URL: dsn})
		assertRedactedError(t, err, secret)
	})
	t.Run("initDatabase fake driver ping and close errors redact token", func(t *testing.T) {
		dsn := "http://h.example?auth_token=" + secret
		RegisterDriver("sqlite", func() Database {
			return &fakeDSNEchoDriver{
				pingErr:  fmt.Errorf("ping failed for %s", dsn),
				closeErr: fmt.Errorf("close failed for %s", dsn),
			}
		})
		_, err := InitDatabase(context.Background(), DatabaseConfig{Backend: "", URL: dsn})
		assertRedactedError(t, err, secret)
	})
}

func TestLoadAuthToken_NeverEchoesConfiguredValue(t *testing.T) {
	const secret = "SECRETTOK"
	_, err := LoadAuthToken(" " + secret)
	if err == nil {
		t.Fatal("expected error for non-eyJ inline value, got nil")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("LoadAuthToken leaked secret %q: %v", secret, err)
	}
}

func TestBuildTursoConnectionString_EscapesSpecialChars(t *testing.T) {
	got := BuildTursoConnectionString("libsql://db.turso.io", `Bearer "SEC&TOK"`)
	if strings.Contains(got, `"`) || strings.Contains(got, " ") || strings.Contains(got, "&TOK") {
		t.Fatalf("expected URL-escaped token, got: %q", got)
	}
}

func assertRedactedError(t *testing.T, err error, secret string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected non-nil error, got nil")
	}
	msg := err.Error()
	if strings.Contains(msg, secret) {
		t.Errorf("error leaked secret %q: %s", secret, msg)
	}
	if !strings.Contains(msg, "[REDACTED]") {
		t.Errorf("expected [REDACTED] in error, got: %s", msg)
	}
}
