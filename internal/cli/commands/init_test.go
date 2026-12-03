package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
)

func TestInitCommand(t *testing.T) {
	defer isolateRootTestObservability(t)()
	tests := []struct {
		name    string
		args    []string
		setup   func(string) error
		wantErr bool
		verify  func(*testing.T, string)
	}{
		{
			name:    "basic initialization",
			args:    []string{"admin", "init", "--non-interactive", "--db", "test-shark.db"},
			setup:   nil,
			wantErr: false,
			verify:  verifyBasicInit,
		},
		{
			name:    "init with custom db path",
			args:    []string{"admin", "init", "--non-interactive", "--db", "custom-db.db"},
			setup:   nil,
			wantErr: false,
			verify:  verifyCustomDBInit,
		},
		{
			name: "init with force flag",
			args: []string{"admin", "init", "--non-interactive", "--force"},
			setup: func(tempDir string) error {
				// Create existing config
				configPath := filepath.Join(tempDir, ".sharkconfig.json")
				return os.WriteFile(configPath, []byte(`{"old":"config"}`), 0644)
			},
			wantErr: false,
			verify:  verifyForceInit,
		},
		{
			name: "idempotent initialization",
			args: []string{"admin", "init", "--non-interactive", "--db", "test-idempotent.db"},
			setup: func(tempDir string) error {
				// Run init once first
				cli.RootCmd.SetArgs([]string{"admin", "init", "--non-interactive", "--db", "test-idempotent.db"})
				return cli.RootCmd.Execute()
			},
			wantErr: false,
			verify:  verifyIdempotentInit,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runInitFixture(t, tt.args, tt.setup, tt.wantErr, tt.verify)
		})
	}
}

func runInitFixture(t *testing.T, args []string, setup func(string) error, wantErr bool, verify func(*testing.T, string)) {
	t.Helper()
	tempDir := t.TempDir()
	t.Chdir(tempDir)
	if setup != nil {
		if err := setup(tempDir); err != nil {
			t.Logf("Setup completed: %v", err)
		}
	}
	cli.RootCmd.SetArgs(args)
	err := cli.RootCmd.Execute()
	if (err != nil) != wantErr {
		t.Errorf("Command error = %v, wantErr %v", err, wantErr)
		return
	}
	if verify != nil && !wantErr {
		verify(t, tempDir)
	}
}

func verifyBasicInit(t *testing.T, tempDir string) {
	t.Helper()
	// Verify database exists
	dbPath := filepath.Join(tempDir, "test-shark.db")
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		t.Error("Database file was not created")
	}

	// Verify docs/plan folder exists.
	folderPath := filepath.Join(tempDir, "docs/plan")
	if _, err := os.Stat(folderPath); os.IsNotExist(err) {
		t.Error("Folder docs/plan was not created")
	}

	// Verify the retired prompt tree is NOT created.
	retiredPromptTree := "shark" + "-templates"
	if _, err := os.Stat(filepath.Join(tempDir, retiredPromptTree)); err == nil {
		t.Error("retired prompt tree should not be created by shark admin init")
	}

	// Verify config exists
	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Error("Config file was not created")
	}
}

func verifyCustomDBInit(t *testing.T, tempDir string) {
	t.Helper()
	// Verify custom database exists
	dbPath := filepath.Join(tempDir, "custom-db.db")
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		t.Error("Custom database file was not created")
	}
}

func verifyForceInit(t *testing.T, tempDir string) {
	t.Helper()
	// Verify config was overwritten
	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("Failed to read config: %v", err)
	}
	// Should contain new default config, not old one
	if string(data) == `{"old":"config"}` {
		t.Error("Config was not overwritten with --force")
	}
}

func verifyIdempotentInit(t *testing.T, tempDir string) {
	t.Helper()
	// Verify database exists after second run
	dbPath := filepath.Join(tempDir, "test-idempotent.db")
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		t.Error("Database file does not exist after second init")
	}
}

func TestInitCommandJSON(t *testing.T) {
	defer isolateRootTestObservability(t)()
	// Create temp directory
	tempDir := t.TempDir()
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Failed to get working directory: %v", err)
	}
	defer func() { _ = os.Chdir(originalDir) }()

	if err := os.Chdir(tempDir); err != nil {
		t.Fatalf("Failed to change to temp directory: %v", err)
	}

	// Execute with --json flag
	cli.RootCmd.SetArgs([]string{"admin", "init", "--non-interactive", "--json", "--db", "test-json.db"})
	err = cli.RootCmd.Execute()
	if err != nil {
		t.Fatalf("Command failed: %v", err)
	}

	// Verify database and config were created even with JSON output
	dbPath := filepath.Join(tempDir, "test-json.db")
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		t.Error("Database file was not created with --json flag")
	}

	configPath := filepath.Join(tempDir, ".sharkconfig.json")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Error("Config file was not created with --json flag")
	}
}
