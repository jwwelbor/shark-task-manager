package workflow

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// WorkflowValidationFinding represents a single validation finding.
type WorkflowValidationFinding struct {
	Level   string `json:"level"`   // "error", "warning", "info"
	Message string `json:"message"` // Human-readable message
	Entity  string `json:"entity"`  // Entity type affected (e.g., "task", "epic")
	File    string `json:"file"`    // Source file path
}

// ValidateWorkflowFiles validates supported workflow sources, checking for
// duplicate definitions and missing required sub-keys. A discovered root JSON
// source is reported through the loader's typed deprecation diagnostic.
// Returns a list of findings (errors, warnings, info).
func ValidateWorkflowFiles(configPath string) []WorkflowValidationFinding {
	// Load the multi-level workflow to get source tracking
	multi, err := LoadMultiLevelWorkflow(configPath)
	if err != nil {
		return []WorkflowValidationFinding{{
			Level:   "error",
			Message: fmt.Sprintf("Failed to load workflow config: %v", err),
			File:    configPath,
		}}
	}

	results := workflowSourceFindings(multi)
	results = append(results, duplicateDefinitionFindings(configPath)...)
	results = append(results, workflowLevelFindings(multi)...)

	// Check for legacy key deprecation
	if multi.HasLegacyTaskKeys {
		results = append(results, WorkflowValidationFinding{
			Level:   "warning",
			Message: "Legacy top-level status_flow keys coexist with task_workflow block. Move task workflow settings into task_workflow or a per-entity YAML workflow file.",
			Entity:  "task",
			File:    configPath,
		})
	}

	return results
}

// workflowSourceFindings reports the source of each entity's workflow.
func workflowSourceFindings(multi *MultiLevelWorkflow) []WorkflowValidationFinding {
	var results []WorkflowValidationFinding
	entityLevels := []string{"epic", "feature", "task", "bug", "change", "tech_debt"}
	for _, level := range entityLevels {
		source := multi.Sources[level]
		results = append(results, WorkflowValidationFinding{
			Level:   "info",
			Message: fmt.Sprintf("%s_workflow source: %s", level, source),
			Entity:  level,
			File:    source,
		})
	}
	return results
}

// duplicateDefinitionFindings warns about entity workflows defined in both the
// config file and the workflow file it references.
func duplicateDefinitionFindings(configPath string) []WorkflowValidationFinding {
	configData, configErr := readRawConfigKeys(configPath)
	if configErr != nil {
		return nil
	}
	workflowFilePath, _ := resolveWorkflowFilePath(configPath, configData, "")
	if workflowFilePath == "" {
		return nil
	}
	workflowData, workflowErr := readRawConfigKeys(workflowFilePath)
	if workflowErr != nil || workflowData == nil {
		return nil
	}
	var results []WorkflowValidationFinding
	entityWorkflowKeys := []string{"epic_workflow", "feature_workflow", "task_workflow", "bug_workflow", "change_workflow", "tech_debt_workflow"}
	for _, key := range entityWorkflowKeys {
		_, inConfig := configData[key]
		_, inWorkflow := workflowData[key]
		if inConfig && inWorkflow {
			level := strings.TrimSuffix(key, "_workflow")
			results = append(results, WorkflowValidationFinding{
				Level:   "warning",
				Message: fmt.Sprintf("Duplicate definition: %s is defined in both %s and %s. Workflow file takes precedence.", key, configPath, workflowFilePath),
				Entity:  level,
			})
		}
	}
	return results
}

// workflowLevelFindings checks each loaded workflow's required sub-keys and
// runs full validation on it.
func workflowLevelFindings(multi *MultiLevelWorkflow) []WorkflowValidationFinding {
	workflowMap := map[string]*WorkflowConfig{
		"epic":      multi.Epic,
		"feature":   multi.Feature,
		"task":      multi.Task,
		"sprint":    multi.Sprint,
		"bug":       multi.Bug,
		"change":    multi.Change,
		"tech_debt": multi.TechDebt,
	}
	var results []WorkflowValidationFinding
	for level, wf := range workflowMap {
		if wf == nil {
			continue
		}
		finding := func(severity, message string) {
			results = append(results, WorkflowValidationFinding{Level: severity, Message: message, Entity: level, File: multi.Sources[level]})
		}
		// Check required sub-keys
		if len(wf.StatusFlow) == 0 {
			finding("warning", fmt.Sprintf("%s_workflow: missing or empty status_flow", level))
		}
		if len(wf.StatusMetadata) == 0 {
			finding("warning", fmt.Sprintf("%s_workflow: missing or empty status_metadata", level))
		}
		// Run full validation
		if err := ValidateWorkflowForLevel(wf, level); err != nil {
			finding("error", fmt.Sprintf("%s_workflow: %v", level, err))
		}
	}
	return results
}

// readRawConfigKeys reads a JSON file and returns the top-level keys as a map.
func readRawConfigKeys(path string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}
