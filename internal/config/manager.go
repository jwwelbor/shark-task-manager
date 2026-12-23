package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config/workflow"
)

// Manager handles config file operations
type Manager struct {
	configPath    string
	config        *Config
	actionService ActionService
}

// NewManager creates a new config manager
func NewManager(configPath string) *Manager {
	return &Manager{
		configPath: configPath,
		config:     nil,
	}
}

// Load reads and parses the config file
func (m *Manager) Load() (*Config, error) {
	data, err := os.ReadFile(m.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			m.config = &Config{RawData: make(map[string]interface{})}
			return m.config, nil
		}
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var rawData map[string]interface{}
	if err := json.Unmarshal(data, &rawData); err != nil {
		return nil, fmt.Errorf("failed to parse config JSON: %w", err)
	}

	config := &Config{RawData: rawData}
	populateTopLevelFields(config, rawData)
	config.Web = parseWebConfig(rawData)
	config.Observability = parseObservabilityConfig(rawData)
	config.AdvanceGuard = parseAdvanceGuardConfig(rawData)
	config.SprintDefaults = parseSprintDefaultsConfig(rawData)
	config.Recent = parseRecentConfig(rawData)

	m.config = config
	return config, nil
}

func populateTopLevelFields(config *Config, rawData map[string]interface{}) {
	config.LastSyncTime = parseLastSyncTime(rawData)
	config.ColorEnabled = rawBoolPtr(rawData, "color_enabled")
	config.JSONOutput = rawBoolPtr(rawData, "json_output")
	rawBoolInto(rawData, "require_rejection_reason", &config.RequireRejectionReason)
	config.InteractiveMode = rawBoolPtr(rawData, "interactive_mode")
	config.Backups = rawBoolPtr(rawData, "backups")
	rawIntInto(rawData, "backup_files", &config.BackupFiles)
	config.TemplateDirectory = rawNonEmptyStringPtr(rawData, "template_directory")
	config.WorkflowConfig = rawNonEmptyStringPtr(rawData, "workflow_config")
	config.SharkDataPath = rawNonEmptyStringPtr(rawData, "shark_data_path")
	config.ClaimTTLSeconds = rawIntPtr(rawData, "claim_ttl_seconds")
	rawIntInto(rawData, "max_parallel_items", &config.MaxParallelItems)
	rawBoolInto(rawData, "sequential_dispatch", &config.SequentialDispatch)
	rawIntInto(rawData, "console_width", &config.ConsoleWidth)
	if raw, ok := rawData["require_owner_approval"]; ok {
		if levels, err := workflow.NormalizeOwnerApprovalLevels(raw); err == nil {
			config.RequireOwnerApproval = levels
		}
	}
	config.TagRequiredForTypes = rawStringSlice(rawData, "tag_required_for")
	config.SizeRequiredForTypes = rawStringSlice(rawData, "size_required_for")
}

func parseLastSyncTime(rawData map[string]interface{}) *time.Time {
	lastSyncStr, ok := rawData["last_sync_time"].(string)
	if !ok || lastSyncStr == "" {
		return nil
	}
	parsedTime, err := time.Parse(time.RFC3339, lastSyncStr)
	if err != nil {
		slog.Warn("Invalid last_sync_time format in config", "error", err)
		return nil
	}
	return &parsedTime
}

func parseWebConfig(rawData map[string]interface{}) *WebConfig {
	webRaw, ok := rawData["web"]
	if !ok {
		return nil
	}
	webData, err := json.Marshal(webRaw)
	if err != nil {
		return nil
	}
	var web WebConfig
	if err := json.Unmarshal(webData, &web); err != nil {
		return nil
	}
	return &web
}

func parseObservabilityConfig(rawData map[string]interface{}) *ObservabilityConfig {
	obsRaw, ok := rawData["observability"].(map[string]interface{})
	if !ok {
		return nil
	}
	var obs ObservabilityConfig
	rawBoolInto(obsRaw, "enabled", &obs.Enabled)
	rawBoolInto(obsRaw, "tracing_enabled", &obs.TracingEnabled)
	rawBoolInto(obsRaw, "metrics_enabled", &obs.MetricsEnabled)
	rawStringInto(obsRaw, "log_level", &obs.LogLevel)
	rawStringInto(obsRaw, "log_format", &obs.LogFormat)
	rawStringInto(obsRaw, "log_file", &obs.LogFile)
	rawStringInto(obsRaw, "exporter", &obs.Exporter)
	rawStringInto(obsRaw, "otlp_endpoint", &obs.OTLPEndpoint)
	rawStringInto(obsRaw, "otlp_protocol", &obs.OTLPProtocol)
	rawBoolInto(obsRaw, "otlp_insecure", &obs.OTLPInsecure)
	rawStringInto(obsRaw, "service_name", &obs.ServiceName)
	rawFloatInto(obsRaw, "sample_rate", &obs.SampleRate)
	rawBoolInto(obsRaw, "capture_agent_transcripts", &obs.CaptureAgentTranscripts)
	rawIntInto(obsRaw, "log_truncate_bytes", &obs.LogTruncateBytes)
	return &obs
}

func parseAdvanceGuardConfig(rawData map[string]interface{}) *AdvanceGuardConfig {
	advanceGuardRaw, ok := rawData["advance_guard"].(map[string]interface{})
	if !ok {
		return nil
	}
	ag := &AdvanceGuardConfig{}
	rawBoolInto(advanceGuardRaw, "enabled", &ag.Enabled)
	rawStringInto(advanceGuardRaw, "mode", &ag.Mode)
	rawBoolInto(advanceGuardRaw, "allow_repeat_with_force", &ag.AllowRepeatWithForce)
	return ag
}

func parseSprintDefaultsConfig(rawData map[string]interface{}) *SprintDefaultsConfig {
	sprintDefaultsRaw, ok := rawData["sprint_defaults"].(map[string]interface{})
	if !ok {
		return nil
	}
	sd := &SprintDefaultsConfig{}
	rawStringInto(sprintDefaultsRaw, "carryover_behavior", &sd.CarryoverBehavior)
	rawBoolInto(sprintDefaultsRaw, "auto_create", &sd.AutoCreate)
	if capacityRaw, ok := sprintDefaultsRaw["capacity"].(map[string]interface{}); ok {
		sd.Capacity = make(map[string]float64, len(capacityRaw))
		for agentType, points := range capacityRaw {
			if p, ok := points.(float64); ok {
				sd.Capacity[agentType] = p
			}
		}
	}
	return sd
}

func parseRecentConfig(rawData map[string]interface{}) *RecentConfig {
	recentRaw, ok := rawData["recent"].(map[string]interface{})
	if !ok {
		return nil
	}
	rc := &RecentConfig{}
	rawIntInto(recentRaw, "default_limit", &rc.DefaultLimit)
	return rc
}

func rawBoolPtr(m map[string]interface{}, key string) *bool {
	if v, ok := m[key].(bool); ok {
		return &v
	}
	return nil
}

func rawIntPtr(m map[string]interface{}, key string) *int {
	if v, ok := m[key].(float64); ok {
		n := int(v)
		return &n
	}
	return nil
}

func rawNonEmptyStringPtr(m map[string]interface{}, key string) *string {
	if v, ok := m[key].(string); ok && v != "" {
		return &v
	}
	return nil
}

func rawBoolInto(m map[string]interface{}, key string, dst *bool) {
	if v, ok := m[key].(bool); ok {
		*dst = v
	}
}

func rawIntInto(m map[string]interface{}, key string, dst *int) {
	if v, ok := m[key].(float64); ok {
		*dst = int(v)
	}
}

func rawFloatInto(m map[string]interface{}, key string, dst *float64) {
	if v, ok := m[key].(float64); ok {
		*dst = v
	}
}

func rawStringInto(m map[string]interface{}, key string, dst *string) {
	if v, ok := m[key].(string); ok {
		*dst = v
	}
}

func rawStringSlice(m map[string]interface{}, key string) []string {
	raw, ok := m[key].([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// GetLastSyncTime returns the last sync timestamp or nil if not set
func (m *Manager) GetLastSyncTime() *time.Time {
	if m.config == nil {
		return nil
	}
	return m.config.LastSyncTime
}

// UpdateLastSyncTime updates the last_sync_time field in the config file.
// Routes through writeRawConfig for atomic write semantics.
func (m *Manager) UpdateLastSyncTime(syncTime time.Time) error {
	if m.config == nil {
		if _, err := m.Load(); err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
	}

	if m.config.RawData == nil {
		m.config.RawData = make(map[string]interface{})
	}
	m.config.RawData["last_sync_time"] = syncTime.Format(time.RFC3339)
	m.config.LastSyncTime = &syncTime

	return writeRawConfig(m.configPath, m.config.RawData)
}

// SetSprintCapacityDefault updates sprint_defaults.capacity.<agentType> in
// .sharkconfig.json. Creates the sprint_defaults section (and the capacity map
// within it) if absent. Follows the same atomic write-to-temp-then-rename pattern
// used by UpdateLastSyncTime so the config file is never left in a partial state.
//
// This method is the production entrypoint for `shark sprint capacity set --default`.
// It mutates only the config file — it does NOT write to the database. Callers that
// need to update a specific sprint's capacity row should use SprintService.SetSprintCapacity.
func (m *Manager) SetSprintCapacityDefault(agentType string, points float64) error {
	// Load current config if not yet loaded
	if m.config == nil {
		if _, err := m.Load(); err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
	}

	if m.config.RawData == nil {
		m.config.RawData = make(map[string]interface{})
	}

	// Navigate or create the sprint_defaults.capacity path in the raw map
	sprintDefaultsRaw, _ := m.config.RawData["sprint_defaults"].(map[string]interface{})
	if sprintDefaultsRaw == nil {
		sprintDefaultsRaw = make(map[string]interface{})
		m.config.RawData["sprint_defaults"] = sprintDefaultsRaw
	}

	capacityRaw, _ := sprintDefaultsRaw["capacity"].(map[string]interface{})
	if capacityRaw == nil {
		capacityRaw = make(map[string]interface{})
		sprintDefaultsRaw["capacity"] = capacityRaw
	}

	capacityRaw[agentType] = points

	// Mirror into in-memory SprintDefaultsConfig so subsequent reads see
	// the new value without a reload.
	if m.config.SprintDefaults == nil {
		m.config.SprintDefaults = &SprintDefaultsConfig{}
	}
	if m.config.SprintDefaults.Capacity == nil {
		m.config.SprintDefaults.Capacity = make(map[string]float64)
	}
	m.config.SprintDefaults.Capacity[agentType] = points

	if err := writeRawConfig(m.configPath, m.config.RawData); err != nil {
		return err
	}

	slog.Info("config.sprint_defaults_updated",
		"agent_type", agentType,
		"points", points,
	)
	return nil
}

// SaveRaw writes the supplied rawData map to path as indented JSON, using an
// atomic temp-file-then-rename pattern (same semantics as UpdateLastSyncTime
// and SetSprintCapacityDefault). It is the single round-trip helper for
// `.sharkconfig.json` writes so callers don't reimplement os.ReadFile →
// json.Unmarshal → json.MarshalIndent → os.WriteFile inline.
//
// Behavior:
//   - HTML escaping disabled (matches existing writers; keeps URLs readable).
//   - Two-space indentation, trailing newline (via json.Encoder.Encode).
//   - Preserves existing file permissions when path already exists; falls
//     back to 0644 for fresh files.
//   - Atomic: writes <path>.tmp, fsync-rename. Cleans up temp file on
//     rename failure.
//
// SaveRaw does NOT mutate Manager state. Pass the path explicitly so callers
// that operate on `.sharkconfig.json` outside the Load()/m.config lifecycle
// (e.g. one-shot mutations from `shark init`) can use it without first
// hydrating a Manager. For Manager-scoped writes that round-trip through
// m.config.RawData, call SaveRaw(m.configPath, m.config.RawData).
func (m *Manager) SaveRaw(path string, rawData map[string]interface{}) error {
	if rawData == nil {
		rawData = map[string]interface{}{}
	}
	return writeRawConfig(path, rawData)
}

// writeRawConfig performs the atomic JSON write used by SaveRaw,
// UpdateLastSyncTime, and SetSprintCapacityDefault.
//
// Uses os.CreateTemp so concurrent writers don't collide on a shared
// `<path>.tmp` filename, and a deferred remove cleans up the temp file
// on any failure path (including a panic mid-write).
func writeRawConfig(path string, rawData map[string]interface{}) error {
	// Preserve existing file permissions; fall back to 0644 for new files.
	var filePerms os.FileMode = 0644
	if info, err := os.Stat(path); err == nil {
		filePerms = info.Mode().Perm()
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(rawData); err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	dir := filepath.Dir(path)
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, base+".tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	// Cleanup if anything below fails or panics.
	removed := false
	defer func() {
		if !removed {
			os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to write temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temp config: %w", err)
	}
	if err := os.Chmod(tmpPath, filePerms); err != nil {
		return fmt.Errorf("failed to set temp config permissions: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("failed to rename config: %w", err)
	}
	removed = true // rename consumed the temp file
	return nil
}

func (m *Manager) GetActionService() (ActionService, error) {
	if m.actionService == nil {
		service, err := NewActionService(m.configPath)
		if err != nil {
			return nil, fmt.Errorf("failed to create action service: %w", err)
		}
		m.actionService = service
	}
	return m.actionService, nil
}
