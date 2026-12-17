package config

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLoadConfig_ValidLastSyncTime tests loading config with valid last_sync_time
func TestLoadConfig_ValidLastSyncTime(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	expectedTime := time.Date(2025, 12, 17, 14, 30, 45, 0, time.FixedZone("PST", -8*3600))
	configData := map[string]interface{}{
		"last_sync_time": expectedTime.Format(time.RFC3339),
		"color_enabled":  true,
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	// Act
	manager := NewManager(configPath)
	config, err := manager.Load()

	// Assert
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if config == nil {
		t.Fatal("Load() returned nil config")
	}

	lastSyncTime := manager.GetLastSyncTime()
	if lastSyncTime == nil {
		t.Fatal("GetLastSyncTime() returned nil")
	}

	// Compare times (allowing for sub-second precision differences due to formatting)
	if !lastSyncTime.Equal(expectedTime) {
		t.Errorf("GetLastSyncTime() = %v, want %v", lastSyncTime, expectedTime)
	}
}

// TestLoadConfig_MissingLastSyncTime tests loading config without last_sync_time
func TestLoadConfig_MissingLastSyncTime(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	configData := map[string]interface{}{
		"color_enabled": true,
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	// Act
	manager := NewManager(configPath)
	config, err := manager.Load()

	// Assert
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if config == nil {
		t.Fatal("Load() returned nil config")
	}

	lastSyncTime := manager.GetLastSyncTime()
	if lastSyncTime != nil {
		t.Errorf("GetLastSyncTime() = %v, want nil", lastSyncTime)
	}
}

func writeManagerConfigFile(t *testing.T, configData map[string]interface{}) string {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	return configPath
}

func readManagerConfigMap(t *testing.T, configPath string) map[string]interface{} {
	t.Helper()
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("Failed to read config: %v", err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Failed to unmarshal config: %v", err)
	}
	return result
}

// TestLoadConfig_InvalidTimestamp tests loading config with invalid timestamp
func TestLoadConfig_InvalidTimestamp(t *testing.T) {
	tests := []struct{ name, timestamp string }{
		{"invalid format", "2025-12-17 14:30:45"},
		{"missing timezone", "2025-12-17T14:30:45"},
		{"invalid date", "2025-13-45T14:30:45Z"},
		{"empty string", ""},
		{"random text", "not a timestamp"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := writeManagerConfigFile(t, map[string]interface{}{
				"last_sync_time": tt.timestamp,
				"color_enabled":  true,
			})
			manager := NewManager(configPath)
			config, err := manager.Load()
			if err != nil {
				t.Fatalf("Load() should not fail with invalid timestamp: %v", err)
			}
			if config == nil {
				t.Fatal("Load() returned nil config")
			}
			if got := manager.GetLastSyncTime(); got != nil {
				t.Errorf("GetLastSyncTime() with invalid timestamp = %v, want nil", got)
			}
		})
	}
}

// TestUpdateLastSyncTime tests updating last_sync_time
func TestUpdateLastSyncTime(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	// Create initial config
	configData := map[string]interface{}{
		"color_enabled": true,
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	manager := NewManager(configPath)
	_, err = manager.Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	// Act
	updateTime := time.Date(2025, 12, 18, 10, 15, 30, 0, time.UTC)
	err = manager.UpdateLastSyncTime(updateTime)

	// Assert
	if err != nil {
		t.Fatalf("UpdateLastSyncTime() failed: %v", err)
	}

	// Reload and verify
	manager2 := NewManager(configPath)
	_, err = manager2.Load()
	if err != nil {
		t.Fatalf("Load() after update failed: %v", err)
	}

	lastSyncTime := manager2.GetLastSyncTime()
	if lastSyncTime == nil {
		t.Fatal("GetLastSyncTime() after update returned nil")
	}

	if !lastSyncTime.Equal(updateTime) {
		t.Errorf("GetLastSyncTime() after update = %v, want %v", lastSyncTime, updateTime)
	}
}

// TestUpdateLastSyncTime_PreservesExistingFields tests that update preserves other config fields
func TestUpdateLastSyncTime_PreservesExistingFields(t *testing.T) {
	expected := map[string]interface{}{
		"color_enabled": true,
		"default_epic":  "E01",
		"default_agent": "backend",
		"json_output":   false,
		"custom_field":  "custom_value",
	}
	configPath := writeManagerConfigFile(t, expected)

	manager := NewManager(configPath)
	if _, err := manager.Load(); err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if err := manager.UpdateLastSyncTime(time.Now()); err != nil {
		t.Fatalf("UpdateLastSyncTime() failed: %v", err)
	}

	result := readManagerConfigMap(t, configPath)
	for k, want := range expected {
		if result[k] != want {
			t.Errorf("%s field = %v, want %v", k, result[k], want)
		}
	}
	if result["last_sync_time"] == nil {
		t.Error("last_sync_time was not added")
	}
}

// TestUpdateLastSyncTime_AtomicWrite tests atomic file update
func TestUpdateLastSyncTime_AtomicWrite(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	configData := map[string]interface{}{
		"color_enabled": true,
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	manager := NewManager(configPath)
	_, err = manager.Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	// Act
	updateTime := time.Now()
	err = manager.UpdateLastSyncTime(updateTime)

	// Assert
	if err != nil {
		t.Fatalf("UpdateLastSyncTime() failed: %v", err)
	}

	// Verify no temp file exists
	tmpPath := configPath + ".tmp"
	if _, err := os.Stat(tmpPath); err == nil {
		t.Error("Temporary file still exists after update")
	}

	// Verify final file exists and is valid JSON
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Error("Config file does not exist after update")
	}

	data, err = os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("Failed to read config after update: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Errorf("Config is not valid JSON after update: %v", err)
	}
}

// TestUpdateLastSyncTime_PreservesPermissions tests that file permissions are preserved
func TestUpdateLastSyncTime_PreservesPermissions(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	configData := map[string]interface{}{
		"color_enabled": true,
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	// Write with specific permissions
	if err := os.WriteFile(configPath, data, 0600); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	// Verify initial permissions
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("Failed to stat config: %v", err)
	}
	initialPerms := info.Mode().Perm()

	manager := NewManager(configPath)
	_, err = manager.Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	// Act
	updateTime := time.Now()
	err = manager.UpdateLastSyncTime(updateTime)

	// Assert
	if err != nil {
		t.Fatalf("UpdateLastSyncTime() failed: %v", err)
	}

	// Check permissions after update
	info, err = os.Stat(configPath)
	if err != nil {
		t.Fatalf("Failed to stat config after update: %v", err)
	}

	finalPerms := info.Mode().Perm()
	if finalPerms != initialPerms {
		t.Errorf("File permissions changed: got %o, want %o", finalPerms, initialPerms)
	}
}

// TestUpdateLastSyncTime_TimezonePreserved tests that timezone is included in timestamp
func TestUpdateLastSyncTime_TimezonePreserved(t *testing.T) {
	configPath := writeManagerConfigFile(t, map[string]interface{}{"color_enabled": true})
	manager := NewManager(configPath)
	if _, err := manager.Load(); err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	pst := time.FixedZone("PST", -8*3600)
	updateTime := time.Date(2025, 12, 18, 10, 15, 30, 0, pst)
	if err := manager.UpdateLastSyncTime(updateTime); err != nil {
		t.Fatalf("UpdateLastSyncTime() failed: %v", err)
	}

	result := readManagerConfigMap(t, configPath)
	timestampStr, ok := result["last_sync_time"].(string)
	if !ok {
		t.Fatal("last_sync_time is not a string")
	}
	parsedTime, err := time.Parse(time.RFC3339, timestampStr)
	if err != nil {
		t.Fatalf("Failed to parse timestamp: %v", err)
	}
	if !parsedTime.Equal(updateTime) {
		t.Errorf("Parsed time = %v, want %v", parsedTime, updateTime)
	}
	if _, offset := parsedTime.Zone(); offset != -8*3600 {
		t.Errorf("Timezone offset = %d, want %d", offset, -8*3600)
	}
}

// TestGetLastSyncTime_BeforeLoad tests calling GetLastSyncTime before Load
func TestGetLastSyncTime_BeforeLoad(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	manager := NewManager(configPath)

	// Act
	lastSyncTime := manager.GetLastSyncTime()

	// Assert
	if lastSyncTime != nil {
		t.Errorf("GetLastSyncTime() before Load() = %v, want nil", lastSyncTime)
	}
}

// TestUpdateLastSyncTime_ConfigNotExists tests updating when config file doesn't exist
func TestUpdateLastSyncTime_ConfigNotExists(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	manager := NewManager(configPath)

	// Act
	updateTime := time.Now()
	err := manager.UpdateLastSyncTime(updateTime)

	// Assert - should create config file with last_sync_time
	if err != nil {
		t.Fatalf("UpdateLastSyncTime() on non-existent config failed: %v", err)
	}

	// Verify file was created
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Error("Config file was not created")
	}

	// Load and verify
	manager2 := NewManager(configPath)
	_, err = manager2.Load()
	if err != nil {
		t.Fatalf("Load() after create failed: %v", err)
	}

	lastSyncTime := manager2.GetLastSyncTime()
	if lastSyncTime == nil {
		t.Fatal("GetLastSyncTime() after create returned nil")
	}

	// Compare with 1 second tolerance (RFC3339 may lose sub-second precision)
	diff := lastSyncTime.Sub(updateTime)
	if diff < 0 {
		diff = -diff
	}
	if diff > time.Second {
		t.Errorf("GetLastSyncTime() after create = %v, want %v (diff: %v)", lastSyncTime, updateTime, diff)
	}
}

// TestUpdateLastSyncTime_MultipleUpdates tests multiple sequential updates
func TestUpdateLastSyncTime_MultipleUpdates(t *testing.T) {
	configPath := writeManagerConfigFile(t, map[string]interface{}{"color_enabled": true})
	manager := NewManager(configPath)
	if _, err := manager.Load(); err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	time3 := time.Date(2025, 12, 18, 12, 0, 0, 0, time.UTC)
	for _, ts := range []time.Time{
		time.Date(2025, 12, 18, 10, 0, 0, 0, time.UTC),
		time.Date(2025, 12, 18, 11, 0, 0, 0, time.UTC),
		time3,
	} {
		if err := manager.UpdateLastSyncTime(ts); err != nil {
			t.Fatalf("UpdateLastSyncTime(%v) failed: %v", ts, err)
		}
	}

	manager2 := NewManager(configPath)
	if _, err := manager2.Load(); err != nil {
		t.Fatalf("Load() after updates failed: %v", err)
	}
	lastSyncTime := manager2.GetLastSyncTime()
	if lastSyncTime == nil {
		t.Fatal("GetLastSyncTime() after updates returned nil")
	}
	if !lastSyncTime.Equal(time3) {
		t.Errorf("GetLastSyncTime() after multiple updates = %v, want %v", lastSyncTime, time3)
	}
}

// TestManager_GetActionService returns working action service
func TestManager_GetActionService(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	// Create minimal config
	configData := map[string]interface{}{
		"status_flow": map[string]interface{}{
			"todo":      []string{"in_progress"},
			"completed": []string{},
		},
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	// Clear workflow cache to force reload
	ClearWorkflowCache()

	// Act
	manager := NewManager(configPath)
	service, err := manager.GetActionService()

	// Assert
	if err != nil {
		t.Fatalf("GetActionService() failed: %v", err)
	}

	if service == nil {
		t.Fatal("GetActionService() returned nil")
	}

	// Verify service works
	ctx := context.Background()
	actions, err := service.GetAllActions(ctx)
	if err != nil {
		t.Fatalf("GetAllActions() failed: %v", err)
	}

	if actions == nil {
		t.Fatal("GetAllActions() returned nil")
	}
}

// TestLoadConfig_ObservabilityLogFile tests that manager.Load() populates LogFile
// from the observability.log_file key in .sharkconfig.json.
// This is a regression test for BUG-001: log_file was not extracted from the raw
// JSON map in the observability block, so ObservabilityConfig.LogFile was always "".
func TestLoadConfig_ObservabilityLogFile(t *testing.T) {
	tests := []struct {
		name        string
		obs         map[string]interface{}
		wantLogFile string
	}{
		{"log_file populated from JSON", map[string]interface{}{"enabled": true, "log_file": "./shark.log"}, "./shark.log"},
		{"absolute log_file path", map[string]interface{}{"enabled": true, "log_file": "/var/log/shark.log"}, "/var/log/shark.log"},
		{"empty log_file remains empty", map[string]interface{}{"enabled": true, "log_file": ""}, ""},
		{"log_file absent defaults to empty", map[string]interface{}{"enabled": true}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := writeManagerConfigFile(t, map[string]interface{}{"observability": tt.obs})
			cfg, err := NewManager(configPath).Load()
			if err != nil {
				t.Fatalf("Load() failed: %v", err)
			}
			if cfg == nil {
				t.Fatal("Load() returned nil config")
			}
			if obs := cfg.GetObservability(); obs.LogFile != tt.wantLogFile {
				t.Errorf("manager.Load() LogFile = %q, want %q", obs.LogFile, tt.wantLogFile)
			}
		})
	}
}

// TestManager_Load_TagRequiredFor tests that Manager.Load() correctly populates
// Config.TagRequiredForTypes from the "tag_required_for" key in the config file.
//
// This is a regression test for the UAT-identified wiring gap (T-E28-F04-001):
// the production Manager.Load() path hand-parses rawData per-key and did NOT
// extract "tag_required_for" into Config.TagRequiredForTypes, so callers that
// reached *config.Config via cli.GetConfig() → Manager.Load() would always see
// an empty slice even when the user had set the key in .sharkconfig.json.
func TestManager_Load_TagRequiredFor(t *testing.T) {
	tests := []struct {
		name    string
		rawJSON string
		want    []string
	}{
		{"tag_required_for populated from JSON", `{"tag_required_for":["task","bug"]}`, []string{"task", "bug"}},
		{"config without tag_required_for key leaves TagRequiredForTypes nil", `{"color_enabled":true}`, nil},
		{"empty tag_required_for array yields nil slice", `{"tag_required_for":[]}`, nil},
		{"non-string elements are skipped", `{"tag_required_for":["task",42,"bug",null]}`, []string{"task", "bug"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
			if err := os.WriteFile(configPath, []byte(tt.rawJSON), 0644); err != nil {
				t.Fatalf("failed to write config: %v", err)
			}
			cfg, err := NewManager(configPath).Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			assertStringSliceEqual(t, cfg.TagRequiredFor(), tt.want)
		})
	}
}

func assertStringSliceEqual(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) || (got == nil) != (want == nil) {
		t.Fatalf("got = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestManager_Load_ClaimTTLSeconds(t *testing.T) {
	t.Run("claim_ttl_seconds populated from JSON including zero", func(t *testing.T) {
		configPath := writeManagerConfigFile(t, map[string]interface{}{"claim_ttl_seconds": 0})
		cfg, err := NewManager(configPath).Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg == nil || cfg.ClaimTTLSeconds == nil {
			t.Fatal("ClaimTTLSeconds is nil; expected explicit zero to be preserved")
		}
		if *cfg.ClaimTTLSeconds != 0 {
			t.Fatalf("ClaimTTLSeconds = %d, want 0", *cfg.ClaimTTLSeconds)
		}
	})

	t.Run("claim_ttl_seconds absent leaves pointer nil", func(t *testing.T) {
		configPath := writeManagerConfigFile(t, map[string]interface{}{"color_enabled": true})
		cfg, err := NewManager(configPath).Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg == nil {
			t.Fatal("Load() returned nil config")
		}
		if cfg.ClaimTTLSeconds != nil {
			t.Fatalf("ClaimTTLSeconds = %d, want nil when key is absent", *cfg.ClaimTTLSeconds)
		}
	})
}

// TestManager_GetActionService_Caching returns same instance on multiple calls
func TestManager_GetActionService_Caching(t *testing.T) {
	// Arrange
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	configData := map[string]interface{}{
		"status_flow": map[string]interface{}{
			"todo": []string{"done"},
			"done": []string{},
		},
	}

	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	ClearWorkflowCache()

	// Act
	manager := NewManager(configPath)
	service1, err := manager.GetActionService()
	if err != nil {
		t.Fatalf("First GetActionService() failed: %v", err)
	}

	service2, err := manager.GetActionService()
	if err != nil {
		t.Fatalf("Second GetActionService() failed: %v", err)
	}

	// Assert - should be same instance
	if service1 != service2 {
		t.Error("expected same service instance on multiple calls")
	}
}

// TestLoadConfig_ConsoleWidth_Present verifies that Manager.Load() populates
// Config.ConsoleWidth from the `console_width` JSON field. CC-036.
func TestLoadConfig_ConsoleWidth_Present(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	configData := map[string]interface{}{
		"console_width": 100,
	}
	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("write: %v", err)
	}

	cfg, err := NewManager(configPath).Load()
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}
	if cfg.ConsoleWidth != 100 {
		t.Errorf("ConsoleWidth = %d, want 100", cfg.ConsoleWidth)
	}
}

// TestLoadConfig_ConsoleWidth_Absent verifies that absence of console_width
// in JSON leaves ConsoleWidth at its zero value (which means "auto-detect"
// per GetConsoleWidth contract). CC-036.
func TestLoadConfig_ConsoleWidth_Absent(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, ".sharkconfig.json")

	configData := map[string]interface{}{
		"color_enabled": true,
	}
	data, err := json.MarshalIndent(configData, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("write: %v", err)
	}

	cfg, err := NewManager(configPath).Load()
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}
	if cfg.ConsoleWidth != 0 {
		t.Errorf("ConsoleWidth = %d, want 0 (unset → auto-detect)", cfg.ConsoleWidth)
	}
}

// --- E19-F05-001: SetSprintCapacityDefault ---

// TC-015-07: SetSprintCapacityDefault persists to .sharkconfig.json correctly.
// Production entrypoint: config.Manager.SetSprintCapacityDefault("backend", 21).
// Lowest allowed mock seam: File I/O (use temp directory with real file writes).
// Counter-factual: an impl that only mutates in-memory returns nil but the file
// is unchanged; a subsequent Load() would still see the old value (nil capacity).
func TestSetSprintCapacityDefault_PersistsToFile(t *testing.T) {
	// Arrange: write initial config to temp file
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")

	initialData := map[string]interface{}{
		"color_enabled": true,
	}
	data, err := json.MarshalIndent(initialData, "", "  ")
	if err != nil {
		t.Fatalf("failed to marshal initial config: %v", err)
	}
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("failed to write initial config: %v", err)
	}

	mgr := NewManager(configPath)
	if _, err := mgr.Load(); err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	// Act: call SetSprintCapacityDefault
	if err := mgr.SetSprintCapacityDefault("backend", 21); err != nil {
		t.Fatalf("SetSprintCapacityDefault() error = %v", err)
	}

	// Assert: read config file from disk (not in-memory) and verify persisted value
	reloadedData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config after SetSprintCapacityDefault: %v", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(reloadedData, &raw); err != nil {
		t.Fatalf("failed to unmarshal config after update: %v", err)
	}

	sprintDefaults, ok := raw["sprint_defaults"].(map[string]interface{})
	if !ok {
		t.Fatalf("sprint_defaults not found or not a map in config file; raw = %v", raw)
	}
	capacity, ok := sprintDefaults["capacity"].(map[string]interface{})
	if !ok {
		t.Fatalf("sprint_defaults.capacity not found or not a map; sprint_defaults = %v", sprintDefaults)
	}
	if capacity["backend"] != float64(21) {
		t.Errorf("sprint_defaults.capacity.backend = %v, want 21", capacity["backend"])
	}
}

// TestSetSprintCapacityDefault_CreatesSprintDefaultsSection verifies that the
// sprint_defaults section is created if absent (not just the capacity entry).
func TestSetSprintCapacityDefault_CreatesSprintDefaultsSection(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")

	initialData := `{}`
	if err := os.WriteFile(configPath, []byte(initialData), 0644); err != nil {
		t.Fatalf("failed to write initial config: %v", err)
	}

	mgr := NewManager(configPath)
	if _, err := mgr.Load(); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if err := mgr.SetSprintCapacityDefault("frontend", 13); err != nil {
		t.Fatalf("SetSprintCapacityDefault() error = %v", err)
	}

	// Load again from disk using a fresh manager
	mgr2 := NewManager(configPath)
	cfg2, err := mgr2.Load()
	if err != nil {
		t.Fatalf("second Load() error = %v", err)
	}
	if cfg2.SprintDefaults == nil {
		t.Fatal("SprintDefaults must not be nil after SetSprintCapacityDefault")
	}
	if cfg2.SprintDefaults.Capacity["frontend"] != 13 {
		t.Errorf("Capacity[frontend] = %v, want 13", cfg2.SprintDefaults.Capacity["frontend"])
	}
}

// TestSetSprintCapacityDefault_UpdatesExistingEntry verifies that calling
// SetSprintCapacityDefault on an already-set agent type updates the value (no duplicates).
func TestSetSprintCapacityDefault_UpdatesExistingEntry(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")

	initialData := `{
		"sprint_defaults": {
			"capacity": {"backend": 10}
		}
	}`
	if err := os.WriteFile(configPath, []byte(initialData), 0644); err != nil {
		t.Fatalf("failed to write initial config: %v", err)
	}

	mgr := NewManager(configPath)
	if _, err := mgr.Load(); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	// Update existing entry
	if err := mgr.SetSprintCapacityDefault("backend", 21); err != nil {
		t.Fatalf("SetSprintCapacityDefault() error = %v", err)
	}

	// Read from disk
	rawBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config error = %v", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(rawBytes, &raw); err != nil {
		t.Fatalf("unmarshal error = %v", err)
	}
	sprintDefaults := raw["sprint_defaults"].(map[string]interface{})
	capacity := sprintDefaults["capacity"].(map[string]interface{})
	if capacity["backend"] != float64(21) {
		t.Errorf("capacity.backend = %v, want 21 after update", capacity["backend"])
	}
}

// --- TD-016: SaveRaw round-trip helper ---

// TestSaveRaw_CreatesNewFile verifies SaveRaw can write to a path that does
// not yet exist. This is the "fresh init" code path for ensureWorkflowConfigField.
func TestSaveRaw_CreatesNewFile(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")

	mgr := NewManager(configPath)
	raw := map[string]interface{}{
		"workflow_config": "shark-data/workflow/",
	}
	if err := mgr.SaveRaw(configPath, raw); err != nil {
		t.Fatalf("SaveRaw() error = %v", err)
	}

	// File must now exist and be valid JSON.
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read after SaveRaw: %v", err)
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("file is not valid JSON: %v", err)
	}
	if parsed["workflow_config"] != "shark-data/workflow/" {
		t.Errorf("workflow_config = %v, want %q", parsed["workflow_config"], "shark-data/workflow/")
	}
}

// TestSaveRaw_PreservesUnknownKeys ensures that round-tripping arbitrary
// top-level keys through SaveRaw does not drop them. The whole motivation
// for TD-016 was that the old inline path used a generic map and so did
// the round-trip in Manager.Load — this test pins that the new helper
// keeps that property.
func TestSaveRaw_PreservesUnknownKeys(t *testing.T) {
	configPath := writeManagerConfigFile(t, map[string]interface{}{
		"color_enabled":           true,
		"workflow_config":         "shark-data/workflow/",
		"some_third_party_plugin": map[string]interface{}{"version": "1.2.3"},
		"opaque_string":           "carry this through verbatim",
	})

	mgr := NewManager(configPath)
	cfg, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}
	cfg.RawData["workflow_config"] = "shark-data/workflow-v2/"
	if err := mgr.SaveRaw(configPath, cfg.RawData); err != nil {
		t.Fatalf("SaveRaw() error = %v", err)
	}

	parsed := readManagerConfigMap(t, configPath)
	wantScalars := map[string]interface{}{
		"color_enabled":   true,
		"workflow_config": "shark-data/workflow-v2/",
		"opaque_string":   "carry this through verbatim",
	}
	for k, want := range wantScalars {
		if parsed[k] != want {
			t.Errorf("%s = %v, want %v", k, parsed[k], want)
		}
	}
	plug, ok := parsed["some_third_party_plugin"].(map[string]interface{})
	if !ok || plug["version"] != "1.2.3" {
		t.Errorf("some_third_party_plugin = %v, want version 1.2.3", parsed["some_third_party_plugin"])
	}
}

// TestSaveRaw_AtomicWriteNoTempLeaked verifies SaveRaw uses the temp-then-rename
// pattern and does not leave a .tmp sibling behind on success. Counter-factual:
// a naive os.WriteFile path would never produce a .tmp file in the first place,
// but it would also be vulnerable to torn writes on crash. The .tmp absence
// after success is the on-disk proof we took the atomic path.
func TestSaveRaw_AtomicWriteNoTempLeaked(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")

	mgr := NewManager(configPath)
	if err := mgr.SaveRaw(configPath, map[string]interface{}{"k": "v"}); err != nil {
		t.Fatalf("SaveRaw(): %v", err)
	}

	// SaveRaw uses os.CreateTemp(dir, base+".tmp-*"), so the real temp pattern
	// is "<base>.tmp-<random>", not "<base>.tmp". Glob the actual pattern;
	// matching the wrong literal made the original assertion vacuous (B2-F6).
	leaked, err := filepath.Glob(configPath + ".tmp-*")
	if err != nil {
		t.Fatalf("glob temp files: %v", err)
	}
	if len(leaked) != 0 {
		t.Errorf("temp file(s) leaked after successful SaveRaw: %v", leaked)
	}

	// The committed file must be valid JSON with the written content.
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read committed config: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("committed config is not valid JSON: %v", err)
	}
	if got["k"] != "v" {
		t.Errorf("committed config = %v, want k=v", got)
	}
}

// TestSaveRaw_PreservesFilePermissions verifies that SaveRaw retains the
// existing file's permission bits on rewrite. Matches the behavior of
// UpdateLastSyncTime so config files keep their mode across mutations.
func TestSaveRaw_PreservesFilePermissions(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")

	// Write with a non-default mode so we can detect whether SaveRaw drops it.
	if err := os.WriteFile(configPath, []byte("{}\n"), 0600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat seed: %v", err)
	}
	initialPerms := info.Mode().Perm()

	mgr := NewManager(configPath)
	if err := mgr.SaveRaw(configPath, map[string]interface{}{"k": "v"}); err != nil {
		t.Fatalf("SaveRaw(): %v", err)
	}

	info, err = os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat after SaveRaw: %v", err)
	}
	if got := info.Mode().Perm(); got != initialPerms {
		t.Errorf("perms = %o, want %o (SaveRaw must preserve existing permissions)", got, initialPerms)
	}
}

// TestSaveRaw_NilRawDataWritesEmptyObject verifies SaveRaw treats a nil
// rawData map as an empty JSON object, matching the defensive
// initialization in writeRawConfig. Prevents NPE-style failures from
// callers that pass cfg.RawData before any keys have been added.
func TestSaveRaw_NilRawDataWritesEmptyObject(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".sharkconfig.json")

	mgr := NewManager(configPath)
	if err := mgr.SaveRaw(configPath, nil); err != nil {
		t.Fatalf("SaveRaw(nil) error = %v", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read after SaveRaw: %v", err)
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("file not valid JSON after SaveRaw(nil): %v", err)
	}
	if len(parsed) != 0 {
		t.Errorf("SaveRaw(nil) wrote %d keys, want 0 (empty object)", len(parsed))
	}
}
