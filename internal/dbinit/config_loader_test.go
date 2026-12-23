package dbinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
)

func TestLoadDatabaseConfig_FallbackOnLoadError(t *testing.T) {
	clearDBEnv(t)
	configDir := t.TempDir()
	defaultDir := t.TempDir()
	configPath := filepath.Join(configDir, ".sharkconfig.json")
	if err := os.WriteFile(configPath, []byte("{invalid json"), 0o644); err != nil {
		t.Fatalf("write malformed config: %v", err)
	}

	cfg, err := LoadDatabaseConfig(configPath, defaultDir, LoadConfigOptions{FallbackOnLoadError: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantURL := filepath.Join(defaultDir, "shark-tasks.db")
	if cfg.Backend != "sqlite" || cfg.URL != wantURL {
		t.Fatalf("got {Backend:%q URL:%q}, want {Backend:%q URL:%q}", cfg.Backend, cfg.URL, "sqlite", wantURL)
	}

	_, err = LoadDatabaseConfig(configPath, defaultDir, LoadConfigOptions{FallbackOnLoadError: false})
	if err == nil {
		t.Fatal("expected load error when FallbackOnLoadError is false, got nil")
	}
}

func TestLoadDatabaseConfig_MissingDatabaseKeyUsesConfigDir(t *testing.T) {
	clearDBEnv(t)
	configDir := t.TempDir()
	defaultDir := t.TempDir()
	writeConfig(t, configDir, map[string]interface{}{"color_enabled": true})
	configPath := filepath.Join(configDir, ".sharkconfig.json")

	cfg, err := LoadDatabaseConfig(configPath, defaultDir, LoadConfigOptions{FallbackOnLoadError: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantURL := filepath.Join(configDir, "shark-tasks.db")
	if cfg.Backend != "sqlite" || cfg.URL != wantURL {
		t.Fatalf("got {Backend:%q URL:%q}, want {Backend:%q URL:%q}", cfg.Backend, cfg.URL, "sqlite", wantURL)
	}
}

func TestLoadDatabaseConfig_InvalidFormatReturnsError(t *testing.T) {
	clearDBEnv(t)
	configDir := t.TempDir()
	writeConfig(t, configDir, map[string]interface{}{"database": "invalid"})
	configPath := filepath.Join(configDir, ".sharkconfig.json")

	for _, fallback := range []bool{false, true} {
		_, err := LoadDatabaseConfig(configPath, configDir, LoadConfigOptions{FallbackOnLoadError: fallback})
		if err == nil {
			t.Fatalf("FallbackOnLoadError=%v: expected error for invalid format, got nil", fallback)
		}
	}
}

func TestLoadDatabaseConfig_ExpandsEnvFields(t *testing.T) {
	clearDBEnv(t)
	configDir := t.TempDir()
	t.Setenv("LOADER_TEST_BACKEND", "turso")
	t.Setenv("LOADER_TEST_URL", "libsql://expanded.turso.io")
	t.Setenv("LOADER_TEST_TOKEN_FILE", "/tmp/expanded-token")
	writeConfig(t, configDir, map[string]interface{}{
		"database": map[string]interface{}{
			"backend":         "$LOADER_TEST_BACKEND",
			"url":             "${LOADER_TEST_URL}",
			"auth_token_file": "$LOADER_TEST_TOKEN_FILE",
		},
	})

	cfg, err := LoadDatabaseConfig(filepath.Join(configDir, ".sharkconfig.json"), configDir, LoadConfigOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Backend != "turso" || cfg.URL != "libsql://expanded.turso.io" || cfg.AuthTokenFile != "/tmp/expanded-token" {
		t.Fatalf("unexpected expanded config: %+v", cfg)
	}
}

func TestResolveTursoURL_AuthTokenFile(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte("file-token-123\n"), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	t.Setenv("TURSO_AUTH_TOKEN", "env-token-ignored")

	got, err := ResolveTursoURL(db.DatabaseConfig{
		Backend:       "turso",
		URL:           "libsql://example.turso.io",
		AuthTokenFile: tokenFile,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "libsql://example.turso.io?authToken=file-token-123"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveTursoURL_MissingAuthTokenFile(t *testing.T) {
	dir := t.TempDir()
	_, err := ResolveTursoURL(db.DatabaseConfig{
		Backend:       "turso",
		URL:           "libsql://example.turso.io",
		AuthTokenFile: filepath.Join(dir, "missing-token"),
	})
	if err == nil {
		t.Fatal("expected error for missing auth token file, got nil")
	}
}

func TestResolveTursoURL_EnvTokenAndPassthrough(t *testing.T) {
	t.Setenv("TURSO_AUTH_TOKEN", "env-token-456")

	got, err := ResolveTursoURL(db.DatabaseConfig{
		Backend: "turso",
		URL:     "libsql://example.turso.io?tls=1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "&authToken=env-token-456") {
		t.Fatalf("got %q, want &authToken=env-token-456", got)
	}

	t.Setenv("TURSO_AUTH_TOKEN", "")
	plain, err := ResolveTursoURL(db.DatabaseConfig{
		Backend: "turso",
		URL:     "libsql://example.turso.io",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if plain != "libsql://example.turso.io" {
		t.Fatalf("got %q, want unchanged URL", plain)
	}
}

func TestParseDatabaseConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".sharkconfig.json")

	got, err := ParseDatabaseConfig(nil, cfgPath)
	if err != nil {
		t.Fatalf("nil config error: %v", err)
	}
	if got.Backend != "sqlite" || got.URL != filepath.Join(dir, "shark-tasks.db") {
		t.Fatalf("nil config default = %+v", got)
	}

	_, err = ParseDatabaseConfig(&config.Config{RawData: map[string]interface{}{"database": []string{"bad"}}}, cfgPath)
	if err == nil {
		t.Fatal("expected error for non-object database section")
	}

	t.Setenv("PARSE_DB_TOKEN_FILE", "/tmp/tok")
	got, err = ParseDatabaseConfig(&config.Config{RawData: map[string]interface{}{
		"database": map[string]interface{}{
			"backend":         "turso",
			"url":             "libsql://example.turso.io",
			"auth_token_file": "$PARSE_DB_TOKEN_FILE",
		},
	}}, cfgPath)
	if err != nil {
		t.Fatalf("valid config error: %v", err)
	}
	if got.Backend != "turso" || got.AuthTokenFile != "/tmp/tok" {
		t.Fatalf("unexpected parsed config: %+v", got)
	}
}
