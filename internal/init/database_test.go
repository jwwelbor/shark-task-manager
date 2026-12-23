package init

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
)

type createDatabaseTestCase struct {
	name          string
	setupFunc     func(string) error
	wantCreated   bool
	wantErr       bool
	checkPerms    bool
	expectedPerms os.FileMode
}

func createDatabaseTestCases() []createDatabaseTestCase {
	return []createDatabaseTestCase{
		{
			name:          "creates new database successfully",
			setupFunc:     nil,
			wantCreated:   true,
			wantErr:       false,
			checkPerms:    runtime.GOOS != "windows",
			expectedPerms: 0600,
		},
		{
			name: "idempotent - database already exists",
			setupFunc: func(dbPath string) error {
				if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
					return err
				}
				database, err := db.InitDB(dbPath)
				if err != nil {
					return err
				}
				return database.Close()
			},
			wantCreated: false,
			wantErr:     false,
		},
		{
			name: "fails with invalid directory path",
			setupFunc: func(dbPath string) error {
				parent := filepath.Dir(dbPath)
				return os.WriteFile(parent, []byte("block"), 0644)
			},
			wantCreated: false,
			wantErr:     true,
		},
	}
}

func verifyCreatedDatabase(t *testing.T, dbPath string, checkPerms bool, expectedPerms os.FileMode) {
	t.Helper()
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		t.Errorf("Database file does not exist at %s", dbPath)
	}
	if checkPerms {
		info, err := os.Stat(dbPath)
		if err != nil {
			t.Fatalf("Failed to stat database: %v", err)
		}
		if gotPerms := info.Mode().Perm(); gotPerms != expectedPerms {
			t.Errorf("Database permissions = %o, want %o", gotPerms, expectedPerms)
		}
	}
	database, err := db.InitDB(dbPath)
	if err != nil {
		t.Errorf("Failed to open created database: %v", err)
		return
	}
	defer database.Close()

	var tableCount int
	if err := database.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table'").Scan(&tableCount); err != nil {
		t.Errorf("Failed to query database: %v", err)
	}
	if tableCount < 4 { // epics, features, tasks, task_history, entity_history
		t.Errorf("Database has %d tables, expected at least 4", tableCount)
	}
}

func TestCreateDatabase(t *testing.T) {
	for _, tt := range createDatabaseTestCases() {
		t.Run(tt.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "test-db", "shark-tasks.db")
			if tt.setupFunc != nil {
				if err := tt.setupFunc(dbPath); err != nil {
					t.Logf("Setup function failed (expected for some tests): %v", err)
				}
			}
			created, err := NewInitializer().createDatabase(context.Background(), dbPath)
			if (err != nil) != tt.wantErr {
				t.Errorf("createDatabase() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if created != tt.wantCreated {
				t.Errorf("createDatabase() created = %v, want %v", created, tt.wantCreated)
			}
			if !tt.wantErr {
				verifyCreatedDatabase(t, dbPath, tt.checkPerms, tt.expectedPerms)
			}
		})
	}
}

func TestCreateDatabaseFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skipping Unix file permissions test on Windows")
	}

	// Create temp directory
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "shark-tasks.db")

	// Create database
	initializer := NewInitializer()
	ctx := context.Background()
	_, err := initializer.createDatabase(ctx, dbPath)
	if err != nil {
		t.Fatalf("createDatabase() failed: %v", err)
	}

	// Check permissions
	info, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("Failed to stat database: %v", err)
	}

	gotPerms := info.Mode().Perm()
	wantPerms := os.FileMode(0600)

	if gotPerms != wantPerms {
		t.Errorf("Database permissions = %o, want %o", gotPerms, wantPerms)
	}
}

func TestCreateDatabaseForeignKeysEnabled(t *testing.T) {
	// Create temp directory
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "shark-tasks.db")

	// Create database
	initializer := NewInitializer()
	ctx := context.Background()
	_, err := initializer.createDatabase(ctx, dbPath)
	if err != nil {
		t.Fatalf("createDatabase() failed: %v", err)
	}

	// Open database and verify foreign keys
	database, err := db.InitDB(dbPath)
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer database.Close()

	var fkEnabled int
	err = database.QueryRow("PRAGMA foreign_keys").Scan(&fkEnabled)
	if err != nil {
		t.Fatalf("Failed to check foreign_keys: %v", err)
	}

	if fkEnabled != 1 {
		t.Errorf("Foreign keys enabled = %d, want 1", fkEnabled)
	}
}

func initAndSeedDatabaseForHasData(t *testing.T, dbName string, stmts []string) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), dbName)
	database, err := db.InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	for _, stmt := range stmts {
		if _, err := database.Exec(stmt); err != nil {
			_ = database.Close()
			t.Fatalf("exec %q failed: %v", stmt, err)
		}
	}
	_ = database.Close()
	return dbPath
}

// TestDatabaseHasData verifies TC-F02-009 (REQ-F-004): empty DB, entity_history-only,
// deliberate legacy task_history-only, and partial DB missing entity_history table.
func TestDatabaseHasData(t *testing.T) {
	initializer := NewInitializer()
	tests := []struct {
		name   string
		dbName string
		label  string
		stmts  []string
		want   bool
	}{
		{name: "empty initialized db returns false", dbName: "empty.db", label: "empty", want: false},
		{
			name:   "entity_history only returns true",
			dbName: "entity_history.db",
			label:  "entity_history-only",
			stmts:  []string{`INSERT INTO entity_history (entity_type, entity_id, to_status) VALUES ('task', 1, 'draft')`},
			want:   true,
		},
		{
			name:   "legacy task_history only returns true",
			dbName: "task_history.db",
			label:  "task_history-only",
			stmts:  []string{`PRAGMA foreign_keys = OFF`, `INSERT INTO task_history (task_id, new_status) VALUES (1, 'draft')`},
			want:   true,
		},
		{name: "missing entity_history table returns false without error", dbName: "partial.db", label: "missing entity_history", stmts: []string{`DROP TABLE entity_history`}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dbPath := initAndSeedDatabaseForHasData(t, tt.dbName, tt.stmts)
			hasData, err := initializer.databaseHasData(dbPath)
			if err != nil {
				t.Fatalf("databaseHasData error = %v", err)
			}
			if hasData != tt.want {
				t.Errorf("databaseHasData(%s) = %v, want %v", tt.label, hasData, tt.want)
			}
		})
	}
}
