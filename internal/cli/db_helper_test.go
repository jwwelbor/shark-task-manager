package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clearDBOverrideEnv(t *testing.T) {
	t.Helper()

	for _, key := range []string{
		"SHARK_DB_BACKEND",
		"SHARK_DB_URL",
		"SHARK_AUTH_TOKEN_FILE",
		"TURSO_AUTH_TOKEN",
	} {
		t.Setenv(key, "")
	}
}

func TestInitializeDatabase_LocalBackend(t *testing.T) {
	clearDBOverrideEnv(t)

	// Create temp directory for test
	tempDir := t.TempDir()

	// Create test config with local backend
	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend": "sqlite",
			"url":     filepath.Join(tempDir, "test.db"),
		},
	}

	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	// Test: Initialize database using config
	ctx := context.Background()
	db, err := InitializeDatabaseFromConfig(ctx, configPath)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	defer db.Close()

	// Verify: Database is connected and working
	if err := db.Ping(ctx); err != nil {
		t.Errorf("expected database to be connected, got ping error: %v", err)
	}

	// Verify: Driver name is correct
	if db.DriverName() != "sqlite" {
		t.Errorf("expected driver 'sqlite', got: %s", db.DriverName())
	}
}

func TestInitializeDatabase_TursoBackend(t *testing.T) {
	clearDBOverrideEnv(t)

	// Skip if no Turso credentials available (integration test)
	tursoURL := os.Getenv("TEST_TURSO_URL")
	tursoToken := os.Getenv("TEST_TURSO_TOKEN")
	if tursoURL == "" || tursoToken == "" {
		t.Skip("Skipping Turso test: TEST_TURSO_URL and TEST_TURSO_TOKEN not set")
	}

	// Create temp directory for test
	tempDir := t.TempDir()

	// Write auth token to file
	tokenFile := filepath.Join(tempDir, "turso-token")
	if err := os.WriteFile(tokenFile, []byte(tursoToken), 0600); err != nil {
		t.Fatalf("failed to write token file: %v", err)
	}

	// Create test config with Turso backend
	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend":         "turso",
			"url":             tursoURL,
			"auth_token_file": tokenFile,
		},
	}

	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	// Test: Initialize database using config
	ctx := context.Background()
	db, err := InitializeDatabaseFromConfig(ctx, configPath)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	defer db.Close()

	// Verify: Database is connected and working
	if err := db.Ping(ctx); err != nil {
		t.Errorf("expected database to be connected, got ping error: %v", err)
	}

	// Verify: Driver name is correct
	if db.DriverName() != "libsql" {
		t.Errorf("expected driver 'libsql', got: %s", db.DriverName())
	}
}

func TestInitializeDatabase_MissingConfig(t *testing.T) {
	clearDBOverrideEnv(t)

	ctx := context.Background()
	_, err := InitializeDatabaseFromConfig(ctx, "/nonexistent/path/.sharkconfig.json")
	if err == nil {
		t.Error("expected error for missing config, got nil")
	}
}

func TestInitializeDatabase_InvalidConfig(t *testing.T) {
	clearDBOverrideEnv(t)

	// Create temp directory for test
	tempDir := t.TempDir()

	// Create invalid config (Turso URL with local backend)
	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend": "local",
			"url":     "libsql://invalid.turso.io", // Wrong URL type for local
		},
	}

	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	// Test: Should fail validation
	ctx := context.Background()
	_, err = InitializeDatabaseFromConfig(ctx, configPath)
	if err == nil {
		t.Error("expected validation error, got nil")
	}
}

func TestGetDatabaseConfig_ParsesConfigCorrectly(t *testing.T) {
	clearDBOverrideEnv(t)

	// Create temp directory for test
	tempDir := t.TempDir()

	// Create test config
	expectedURL := "libsql://test.turso.io"
	expectedTokenFile := "/path/to/token"

	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend":         "turso",
			"url":             expectedURL,
			"auth_token_file": expectedTokenFile,
		},
	}

	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	// Test: Parse config
	dbConfig, err := GetDatabaseConfig(configPath)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Verify: Config fields are correct
	if dbConfig.Backend != "turso" {
		t.Errorf("expected backend 'turso', got: %s", dbConfig.Backend)
	}

	if dbConfig.URL != expectedURL {
		t.Errorf("expected URL %s, got: %s", expectedURL, dbConfig.URL)
	}

	if dbConfig.AuthTokenFile != expectedTokenFile {
		t.Errorf("expected auth_token_file %s, got: %s", expectedTokenFile, dbConfig.AuthTokenFile)
	}
}

func TestGetDatabaseConfig_FallbackToLocalDB(t *testing.T) {
	clearDBOverrideEnv(t)

	// Create temp directory for test
	tempDir := t.TempDir()

	// Create config WITHOUT database section (should fall back to local DB)
	cfg := map[string]interface{}{
		"color_enabled": true,
	}

	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	// Test: Parse config should fall back to local database
	dbConfig, err := GetDatabaseConfig(configPath)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Verify: Falls back to local SQLite
	if dbConfig.Backend != "sqlite" && dbConfig.Backend != "local" {
		t.Errorf("expected backend 'sqlite' or 'local', got: %s", dbConfig.Backend)
	}

	// Should have a default URL (shark-tasks.db)
	if dbConfig.URL == "" {
		t.Error("expected default URL, got empty string")
	}
}

func TestGetDatabaseConfig_IgnoresAmbientDatabaseOverrideEnv(t *testing.T) {
	clearDBOverrideEnv(t)

	tempDir := t.TempDir()
	configuredURL := filepath.Join(tempDir, "configured.db")

	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend": "sqlite",
			"url":     configuredURL,
		},
	}

	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	t.Setenv("SHARK_DB_BACKEND", "turso")
	t.Setenv("SHARK_DB_URL", "libsql://wrong.turso.io")
	t.Setenv("SHARK_AUTH_TOKEN_FILE", "/tmp/wrong-token")

	dbConfig, err := GetDatabaseConfig(configPath)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if dbConfig.Backend != "sqlite" {
		t.Fatalf("backend = %q, want %q", dbConfig.Backend, "sqlite")
	}
	if dbConfig.URL != configuredURL {
		t.Fatalf("url = %q, want %q", dbConfig.URL, configuredURL)
	}
	if dbConfig.AuthTokenFile != "" {
		t.Fatalf("auth_token_file = %q, want empty", dbConfig.AuthTokenFile)
	}
}

func TestGetDatabaseConfig_LoadErrorReturnsError(t *testing.T) {
	clearDBOverrideEnv(t)

	// config.Manager.Load() returns an empty Config on os.IsNotExist, so use
	// malformed JSON to exercise FallbackOnLoadError: false.
	configPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
	if err := os.WriteFile(configPath, []byte("{invalid json"), 0o644); err != nil {
		t.Fatalf("failed to write malformed config: %v", err)
	}
	_, err := GetDatabaseConfig(configPath)
	if err == nil {
		t.Fatal("expected error for malformed config file, got nil")
	}
}

func TestGetDatabaseConfig_FallbackUsesConfigDir(t *testing.T) {
	clearDBOverrideEnv(t)

	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	if err := os.WriteFile(configPath, []byte(`{"color_enabled":true}`), 0o644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	dbConfig, err := GetDatabaseConfig(configPath)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	wantURL := filepath.Join(tempDir, "shark-tasks.db")
	if dbConfig.Backend != "sqlite" || dbConfig.URL != wantURL {
		t.Fatalf("got {Backend:%q URL:%q}, want {Backend:%q URL:%q}", dbConfig.Backend, dbConfig.URL, "sqlite", wantURL)
	}
}

func TestGetDatabaseConfig_EnvExpansion(t *testing.T) {
	clearDBOverrideEnv(t)

	tempDir := t.TempDir()
	t.Setenv("CLI_DB_BACKEND", "turso")
	t.Setenv("CLI_DB_URL", "libsql://cli-expanded.turso.io")
	t.Setenv("CLI_DB_TOKEN_FILE", "/tmp/cli-token")

	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend":         "$CLI_DB_BACKEND",
			"url":             "${CLI_DB_URL}",
			"auth_token_file": "$CLI_DB_TOKEN_FILE",
		},
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}
	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	dbConfig, err := GetDatabaseConfig(configPath)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if dbConfig.Backend != "turso" || dbConfig.URL != "libsql://cli-expanded.turso.io" || dbConfig.AuthTokenFile != "/tmp/cli-token" {
		t.Fatalf("unexpected expanded config: %+v", dbConfig)
	}
}

func TestInitializeDatabase_BackendLocalAlias(t *testing.T) {
	clearDBOverrideEnv(t)

	tempDir := t.TempDir()
	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend": "local",
			"url":     filepath.Join(tempDir, "local-alias.db"),
		},
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}
	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	ctx := context.Background()
	database, err := InitializeDatabaseFromConfig(ctx, configPath)
	if err != nil {
		t.Fatalf("expected no error for backend 'local', got: %v", err)
	}
	defer database.Close()

	if err := database.Ping(ctx); err != nil {
		t.Fatalf("expected ping success, got: %v", err)
	}
	if database.DriverName() != "sqlite" {
		t.Fatalf("driver = %q, want %q", database.DriverName(), "sqlite")
	}
}

func writeDBHelperTestConfig(t *testing.T, backend, rawURL, tokenFile string) string {
	t.Helper()
	cfg := map[string]interface{}{
		"database": map[string]interface{}{
			"backend":         backend,
			"url":             rawURL,
			"auth_token_file": tokenFile,
		},
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}
	configPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	return configPath
}

func TestInitializeDatabase_RedactsAuthToken(t *testing.T) {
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
		{"turso inline non-eyJ auth_token_file", "turso", "libsql://h.example", "", " " + secret, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearDBOverrideEnv(t)
			t.Setenv("TURSO_AUTH_TOKEN", tc.envToken)
			configPath := writeDBHelperTestConfig(t, tc.backend, tc.url, tc.tokenFile)

			_, err := InitializeDatabaseFromConfig(context.Background(), configPath)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			msg := err.Error()
			if strings.Contains(msg, secret) {
				t.Fatalf("error leaked secret token: %q", msg)
			}
			if tc.wantRedact && !strings.Contains(msg, "[REDACTED]") {
				t.Fatalf("error %q should contain [REDACTED]", msg)
			}
		})
	}
}
