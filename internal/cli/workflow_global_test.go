package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
)

func TestGetWorkflowService_ReturnsNonNil(t *testing.T) {
	// Setup: Use temp directory with no config (falls back to defaults)
	tmpDir := t.TempDir()

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Failed to get current working directory: %v", err)
	}
	defer func() {
		if err := os.Chdir(origWd); err != nil {
			t.Errorf("Failed to restore working directory: %v", err)
		}
	}()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Failed to change to temp directory: %v", err)
	}

	defer ResetWorkflowService()
	defer config.ClearWorkflowCache()

	svc := GetWorkflowService()
	if svc == nil {
		t.Fatal("Expected non-nil workflow service, got nil")
	}
}

func TestGetWorkflowService_ReturnsSameInstance(t *testing.T) {
	// Setup: Use temp directory
	tmpDir := t.TempDir()

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Failed to get current working directory: %v", err)
	}
	defer func() {
		if err := os.Chdir(origWd); err != nil {
			t.Errorf("Failed to restore working directory: %v", err)
		}
	}()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Failed to change to temp directory: %v", err)
	}

	defer ResetWorkflowService()
	defer config.ClearWorkflowCache()

	svc1 := GetWorkflowService()
	svc2 := GetWorkflowService()

	if svc1 != svc2 {
		t.Error("Expected same instance on multiple calls, got different instances")
	}
}

func TestResetWorkflowService_ClearsCache(t *testing.T) {
	// Setup: Use temp directory
	tmpDir := t.TempDir()

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Failed to get current working directory: %v", err)
	}
	defer func() {
		if err := os.Chdir(origWd); err != nil {
			t.Errorf("Failed to restore working directory: %v", err)
		}
	}()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Failed to change to temp directory: %v", err)
	}

	defer ResetWorkflowService()
	defer config.ClearWorkflowCache()

	// Get first instance
	svc1 := GetWorkflowService()
	if svc1 == nil {
		t.Fatal("Expected non-nil workflow service, got nil")
	}

	// Reset clears the cache
	ResetWorkflowService()
	config.ClearWorkflowCache()

	// Get second instance - should be a new one
	svc2 := GetWorkflowService()
	if svc2 == nil {
		t.Fatal("Expected non-nil workflow service after reset, got nil")
	}

	if svc1 == svc2 {
		t.Error("Expected different instance after reset, got same pointer")
	}
}

func TestGetWorkflowService_FallsBackToDefaults(t *testing.T) {
	// Setup: Use temp directory with no .sharkconfig.json
	tmpDir := t.TempDir()

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Failed to get current working directory: %v", err)
	}
	defer func() {
		if err := os.Chdir(origWd); err != nil {
			t.Errorf("Failed to restore working directory: %v", err)
		}
	}()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Failed to change to temp directory: %v", err)
	}

	defer ResetWorkflowService()
	defer config.ClearWorkflowCache()

	svc := GetWorkflowService()
	if svc == nil {
		t.Fatal("Expected non-nil workflow service with defaults, got nil")
	}

	// Verify that the service provides valid default behavior
	// The default workflow should define at least some statuses
	wf := svc.GetWorkflow()
	if wf == nil {
		t.Fatal("Expected non-nil workflow config from default service")
	}

	// Default workflow should have a default status for new tasks
	defaultStatus := svc.GetDefaultStatus()
	if defaultStatus == "" {
		t.Error("Expected non-empty default status from fallback workflow")
	}
}

func chdirTempWorkflowDir(t *testing.T) string {
	t.Helper()
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)
	t.Cleanup(func() {
		ResetWorkflowService()
		config.ClearWorkflowCache()
	})
	return tmpDir
}

func TestGetWorkflowService_LoadsFromConfig(t *testing.T) {
	tmpDir := chdirTempWorkflowDir(t)
	configContent := `{
		"status_metadata": {
			"custom_status": {
				"color": "blue",
				"phase": "development",
				"progress_weight": 50,
				"responsibility": "agent",
				"blocks_feature": false
			},
			"done": {
				"color": "green",
				"phase": "done",
				"progress_weight": 100,
				"responsibility": "none",
				"blocks_feature": false
			}
		},
		"status_flow": {
			"custom_status": ["done"],
			"done": []
		},
		"special_statuses": {
			"_start_": ["custom_status"],
			"_complete_": ["done"]
		}
	}`
	if err := os.WriteFile(tmpDir+"/.sharkconfig.json", []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}
	svc := GetWorkflowService()
	if svc == nil {
		t.Fatal("Expected non-nil workflow service, got nil")
	}
	if defaultStatus := svc.GetDefaultStatus(); defaultStatus != "custom_status" {
		t.Errorf("Expected default status 'custom_status' from config, got %q", defaultStatus)
	}
}

func TestGetWorkflowService_UsesExplicitConfigWithoutChangingProjectRoot(t *testing.T) {
	project := t.TempDir()
	explicitConfig := filepath.Join(t.TempDir(), ".sharkconfig.json")
	writeWorkflowServiceConfig(t, filepath.Join(project, ".sharkconfig.json"), "root")
	writeWorkflowServiceConfig(t, explicitConfig, "explicit")

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	originalConfigFile := GlobalConfig.ConfigFile
	t.Cleanup(func() {
		GlobalConfig.ConfigFile = originalConfigFile
		ResetWorkflowService()
		config.ClearWorkflowCache()
		if err := os.Chdir(originalWD); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})
	if err := os.Chdir(project); err != nil {
		t.Fatalf("change to project directory: %v", err)
	}
	GlobalConfig.ConfigFile = explicitConfig
	ResetWorkflowService()
	config.ClearWorkflowCache()

	svc := GetWorkflowService()
	if got := svc.GetDefaultStatus(); got != "explicit" {
		t.Fatalf("workflow default status = %q, want explicit", got)
	}
	if got := svc.ProjectRoot(); got != project {
		t.Fatalf("workflow project root = %q, want %q", got, project)
	}
}

func writeWorkflowServiceConfig(t *testing.T, path, start string) {
	t.Helper()
	contents := `{"task_workflow":{"status_flow_version":"1.0","special_statuses":{"_start_":["` + start + `"],"_complete_":["done"]},"status_flow":{"` + start + `":["done"],"done":[]},"status_metadata":{"` + start + `":{"phase":"development","progress_weight":0},"done":{"phase":"done","progress_weight":1}}}}`
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatalf("write workflow config: %v", err)
	}
}

func TestGetWorkflowService_ThreadSafety(t *testing.T) {
	chdirTempWorkflowDir(t)
	const numGoroutines = 20
	var wg sync.WaitGroup
	results := make(chan *struct{ ptr uintptr }, numGoroutines)

	wg.Add(numGoroutines)
	for i := 0; i < numGoroutines; i++ {
		go func() {
			defer wg.Done()
			svc := GetWorkflowService()
			if svc == nil {
				t.Error("GetWorkflowService returned nil in goroutine")
			}
			results <- &struct{ ptr uintptr }{ptr: 0}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()
	count := 0
	for range results {
		count++
	}
	if count != numGoroutines {
		t.Errorf("Expected %d results, got %d", numGoroutines, count)
	}
	if svc := GetWorkflowService(); svc == nil {
		t.Fatal("Expected non-nil workflow service after concurrent access")
	}
}

func setupConcurrentResetStressEnv(t *testing.T) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "stress.db")
	cfgJSON := fmt.Sprintf(`{"database":{"backend":"sqlite","url":%q}}`, dbPath)
	if err := os.WriteFile(filepath.Join(tmpDir, ".sharkconfig.json"), []byte(cfgJSON), 0o600); err != nil {
		t.Fatalf("write stress config: %v", err)
	}
	origCfg, origDB := GlobalConfig.ConfigFile, GlobalConfig.DBPath
	dbFlag := RootCmd.PersistentFlags().Lookup("db")
	var origDBVal string
	var origDBChanged bool
	if dbFlag != nil {
		origDBVal, origDBChanged = dbFlag.Value.String(), dbFlag.Changed
		dbFlag.Changed = false
	}
	GlobalConfig.ConfigFile, GlobalConfig.DBPath = "", ""
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir temp dir: %v", err)
	}
	t.Cleanup(func() {
		ResetServices()
		ResetWorkflowService()
		ResetDB()
		config.ClearWorkflowCache()
		GlobalConfig.ConfigFile, GlobalConfig.DBPath = origCfg, origDB
		if dbFlag != nil {
			if setErr := dbFlag.Value.Set(origDBVal); setErr != nil {
				t.Errorf("restore --db flag: %v", setErr)
			}
			dbFlag.Changed = origDBChanged
		}
		if chdirErr := os.Chdir(origWd); chdirErr != nil {
			t.Errorf("restore working directory: %v", chdirErr)
		}
	})
	ResetDB()
	if _, err := GetDB(context.Background()); err != nil {
		t.Fatalf("pre-init GetDB: %v", err)
	}
	ResetDB()
}

func TestAtomicSingletons_ConcurrentResetStress(t *testing.T) {
	setupConcurrentResetStressEnv(t)

	const workers = 16
	const iters = 25
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iters; j++ {
				_ = GetWorkflowService()
				_ = GetConfigService()
				_, _ = GetDB(context.Background())
				_ = loadContainer()
				_ = loadObsContainer()
				if (id+j)%7 == 0 {
					ResetWorkflowService()
					ResetServices()
					ResetDB()
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestGetDB_ConcurrentResetDuringColdInit(t *testing.T) {
	setupConcurrentResetStressEnv(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	delays := []time.Duration{
		1 * time.Millisecond,
		3 * time.Millisecond,
		5 * time.Millisecond,
		8 * time.Millisecond,
		12 * time.Millisecond,
	}
	for i, delay := range delays {
		dbPath := filepath.Join(cwd, fmt.Sprintf("cold-%d.db", i))
		cfgJSON := fmt.Sprintf(`{"database":{"backend":"sqlite","url":%q}}`, dbPath)
		if err := os.WriteFile(filepath.Join(cwd, ".sharkconfig.json"), []byte(cfgJSON), 0o600); err != nil {
			t.Fatalf("write cold config: %v", err)
		}
		ResetDB()
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = GetDB(context.Background())
		}()
		time.Sleep(delay)
		ResetDB()
		wg.Wait()
	}
}
