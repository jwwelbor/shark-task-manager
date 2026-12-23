package sharkdata

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	yaml "gopkg.in/yaml.v3"
)

// EntityWorkflowFile pairs a canonical entity workflow slot with its YAML
// filename under shark-data/workflow/. Filenames use kebab-case to match the
// canonical Shark 2.0 layout (tech-debt.yaml, not tech_debt.yaml).
type EntityWorkflowFile struct {
	Slot     string
	Filename string
}

// entityWorkflowFiles is the single source of truth for per-entity workflow
// files, shared with internal/config/workflow/yaml_loader.go via
// EntityWorkflowFiles().
var entityWorkflowFiles = []EntityWorkflowFile{
	{Slot: "epic", Filename: "epic.yaml"},
	{Slot: "feature", Filename: "feature.yaml"},
	{Slot: "task", Filename: "task.yaml"},
	{Slot: "bug", Filename: "bug.yaml"},
	{Slot: "change", Filename: "change.yaml"},
	{Slot: "tech_debt", Filename: "tech-debt.yaml"},
	{Slot: "question", Filename: "question.yaml"},
	{Slot: "sprint", Filename: "sprint.yaml"},
}

// EntityWorkflowFiles returns a fresh defensive copy of the canonical
// per-entity workflow slot/filename pairs.
func EntityWorkflowFiles() []EntityWorkflowFile {
	out := make([]EntityWorkflowFile, len(entityWorkflowFiles))
	copy(out, entityWorkflowFiles)
	return out
}

// expectedWorkflowFiles is the canonical set of per-entity workflow YAML
// filenames the engine expects to find under shark-data/workflow/. When any
// of these files is absent, shark validate reports an error: the engine will
// silently fall back to the embedded route-based default at runtime, which
// can change dispatch behavior in hard-to-diagnose ways (B023).
var expectedWorkflowFiles = buildExpectedWorkflowFiles()

func buildExpectedWorkflowFiles() []string {
	files := make([]string, len(entityWorkflowFiles))
	for i, entry := range entityWorkflowFiles {
		files[i] = entry.Filename
	}
	return files
}

func isYAMLFilename(name string) bool {
	return strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}

func workflowSlugFromFilename(name string) (string, bool) {
	switch {
	case strings.HasSuffix(name, ".yaml"):
		return strings.ReplaceAll(strings.TrimSuffix(name, ".yaml"), "-", "_"), true
	case strings.HasSuffix(name, ".yml"):
		return strings.ReplaceAll(strings.TrimSuffix(name, ".yml"), "-", "_"), true
	default:
		return "", false
	}
}

func validateWorkflowYAML(workflowDir string, report *ValidationReport) {
	if _, err := os.Stat(workflowDir); err != nil {
		// workflow/ is optional in F3; F4 populates it.
		return
	}

	checkExpectedWorkflowFiles(workflowDir, report)

	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		report.AddIssue(IssueLevelError, "workflow/", fmt.Sprintf("read workflow dir: %v", err))
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !isYAMLFilename(entry.Name()) {
			continue
		}
		validateSingleWorkflowYAML(workflowDir, entry.Name(), report)
	}
}

func checkExpectedWorkflowFiles(workflowDir string, report *ValidationReport) {
	// Check that every expected per-entity workflow file is present.
	// A missing file means the engine will silently fall back to hardcoded
	// defaults at runtime — that config drift is precisely what shark validate
	// is meant to catch before the worker hits it.
	for _, filename := range expectedWorkflowFiles {
		full := filepath.Join(workflowDir, filename)
		if _, err := os.Stat(full); errors.Is(err, fs.ErrNotExist) {
			report.AddIssue(
				IssueLevelError,
				"workflow/"+filename,
				fmt.Sprintf("missing expected workflow file %q — engine will silently fall back to built-in defaults (run 'shark upgrade' to restore)", filename),
			)
		}
	}
}

func validateSingleWorkflowYAML(workflowDir, name string, report *ValidationReport) {
	yamlPath := "workflow/" + name
	data, err := os.ReadFile(filepath.Join(workflowDir, name))
	if err != nil {
		report.AddIssue(IssueLevelError, yamlPath, fmt.Sprintf("read: %v", err))
		return
	}
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		report.AddIssue(IssueLevelError, yamlPath, fmt.Sprintf("invalid YAML: %v", err))
		return
	}
	validateWorkflowYAMLShape(yamlPath, raw, report)
}

func validateWorkflowYAMLShape(yamlPath string, raw map[string]interface{}, report *ValidationReport) {
	// Route-based (steps:) vs legacy (status_flow:) shape. The route-based
	// schema (E35) merges status_flow + status_metadata + special_statuses
	// into a single steps: block; the loader derives the legacy maps at load
	// time, so steps-only files carry neither legacy map on disk. Branch on
	// the shape and apply the matching shape-level checks. Deep route-based
	// validation (core outcomes, alias collisions, reachability) lives in the
	// config/workflow validator; keeping this pass raw-map/shape-level avoids
	// a sharkdata -> config/workflow import edge.
	_, hasSteps := raw["steps"]
	_, hasFlow := raw["status_flow"]
	switch {
	case hasSteps:
		steps, ok := raw["steps"].(map[string]interface{})
		if !ok || len(steps) == 0 {
			report.AddIssue(IssueLevelError, yamlPath, "route-based workflow has an empty or malformed 'steps' block")
		}
		if _, ok := raw["start"]; !ok {
			report.AddIssue(IssueLevelWarning, yamlPath, "route-based workflow missing 'start' (engine cannot determine the entry step)")
		}
	case hasFlow:
		if _, ok := raw["special_statuses"]; !ok {
			report.AddIssue(IssueLevelWarning, yamlPath, "missing 'special_statuses' (engine will use defaults)")
		}
	default:
		report.AddIssue(IssueLevelError, yamlPath, "missing required key 'steps' (route-based) or 'status_flow' (legacy)")
	}
}

// validateWorkflowAgentRefs walks all workflow YAML files and cross-checks
// every agent_type, instruction_template, prompt, and skills reference against
// the agents/, prompts/, and skills/ directories in the data root. It also
// rejects legacy route aliases in shipped workflow content.
func validateWorkflowAgentRefs(workflowDir, dataRoot string, report *ValidationReport) {
	if _, err := os.Stat(workflowDir); err != nil {
		return
	}

	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		return
	}

	agentsDir := filepath.Join(dataRoot, "agents")
	promptsDir := filepath.Join(dataRoot, "prompts")
	skillsDir := filepath.Join(dataRoot, "skills")

	for _, entry := range entries {
		if entry.IsDir() || !isYAMLFilename(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(workflowDir, entry.Name()))
		if err != nil {
			continue // already reported by validateWorkflowYAML
		}
		var raw map[string]interface{}
		if err := yaml.Unmarshal(data, &raw); err != nil {
			continue // already reported by validateWorkflowYAML
		}
		extractWorkflowRefs(raw, "workflow/"+entry.Name(), agentsDir, promptsDir, skillsDir, report)
	}
}

// extractWorkflowRefs recursively walks a decoded YAML map and checks agent and
// prompt references against the agents/ and prompts/ directories. It resolves
// both the legacy keys ("agent_type", "instruction_template") and the
// route-based step keys ("agent", "prompt") introduced by the consolidated
// steps: schema (E35).
func extractWorkflowRefs(v interface{}, yamlPath, agentsDir, promptsDir, skillsDir string, report *ValidationReport) {
	switch node := v.(type) {
	case map[string]interface{}:
		extractWorkflowMapRefs(node, yamlPath, agentsDir, promptsDir, skillsDir, report)
	case []interface{}:
		for _, item := range node {
			extractWorkflowRefs(item, yamlPath, agentsDir, promptsDir, skillsDir, report)
		}
	}
}

func extractWorkflowMapRefs(node map[string]interface{}, yamlPath, agentsDir, promptsDir, skillsDir string, report *ValidationReport) {
	for key, val := range node {
		switch key {
		case "agent_type", "agent":
			validateWorkflowAgentRef(key, val, yamlPath, agentsDir, report)
		case "instruction_template", "prompt":
			validateWorkflowPromptRef(key, val, yamlPath, promptsDir, report)
		case "skills":
			validateWorkflowSkillRefs(val, yamlPath, skillsDir, report)
		case "aliases":
			validateWorkflowAliases(val, yamlPath, report)
		default:
			extractWorkflowRefs(val, yamlPath, agentsDir, promptsDir, skillsDir, report)
		}
	}
}

func validateWorkflowAgentRef(key string, val interface{}, yamlPath, agentsDir string, report *ValidationReport) {
	agentType, ok := val.(string)
	if !ok || agentType == "" {
		return
	}
	agentFile := filepath.Join(agentsDir, agentType+".md")
	if !fileExists(agentFile) {
		report.AddIssue(
			IssueLevelError,
			yamlPath,
			fmt.Sprintf("workflow references %s %q but %s does not exist", key, agentType, filepath.ToSlash(agentFile)),
		)
	}
}

func validateWorkflowPromptRef(key string, val interface{}, yamlPath, promptsDir string, report *ValidationReport) {
	tmpl, ok := val.(string)
	if !ok || tmpl == "" {
		return
	}
	promptFile := filepath.Join(promptsDir, filepath.FromSlash(tmpl))
	overrideFile := filepath.Join(filepath.Dir(promptsDir), "overrides", "prompts", filepath.FromSlash(tmpl))
	if !fileExists(promptFile) && !fileExists(overrideFile) {
		report.AddIssue(
			IssueLevelError,
			yamlPath,
			fmt.Sprintf("workflow references %s %q but %s does not exist", key, tmpl, filepath.ToSlash(promptFile)),
		)
	}
}

func validateWorkflowSkillRefs(v interface{}, yamlPath, skillsDir string, report *ValidationReport) {
	for _, skill := range stringList(v) {
		if skill == "" {
			continue
		}
		skillFile := filepath.Join(skillsDir, filepath.FromSlash(skill), "SKILL.md")
		overrideFile := filepath.Join(filepath.Dir(skillsDir), "overrides", "skills", filepath.FromSlash(skill), "SKILL.md")
		if !fileExists(skillFile) && !fileExists(overrideFile) {
			report.AddIssue(
				IssueLevelError,
				yamlPath,
				fmt.Sprintf("workflow references skill %q but %s does not exist", skill, filepath.ToSlash(skillFile)),
			)
		}
	}
}

func validateWorkflowAliases(v interface{}, yamlPath string, report *ValidationReport) {
	for _, alias := range stringList(v) {
		if isLegacyWorkflowAlias(alias, yamlPath) {
			report.AddIssue(
				IssueLevelError,
				yamlPath,
				fmt.Sprintf("workflow alias %q uses removed legacy status language", alias),
			)
		}
	}
}

func stringList(v interface{}) []string {
	switch values := v.(type) {
	case []string:
		return values
	case []interface{}:
		out := make([]string, 0, len(values))
		for _, value := range values {
			if s, ok := value.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func isLegacyWorkflowAlias(alias, yamlPath string) bool {
	if strings.HasPrefix(alias, "ready_for_") {
		return true
	}
	if !strings.HasPrefix(alias, "in_") {
		return false
	}
	// tech-debt uses in_progress as the canonical step name; it should not be
	// an alias, but older extracted bundles may still carry it while migrating.
	return !(alias == "in_progress" && strings.HasSuffix(yamlPath, "tech-debt.yaml"))
}

// collectWorkflowPromptRefs returns a map of entity slug -> all prompt/
// instruction_template string values found in each *.yaml file in workflowDir.
func collectWorkflowPromptRefs(workflowDir string) (map[string][]string, error) {
	result := make(map[string][]string)
	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return result, nil
		}
		return nil, fmt.Errorf("collectWorkflowPromptRefs: read dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		slug, ok := workflowSlugFromFilename(entry.Name())
		if !ok {
			continue
		}
		if refs := readPromptRefsFromFile(filepath.Join(workflowDir, entry.Name())); refs != nil {
			result[slug] = refs
		}
	}
	return result, nil
}

func readPromptRefsFromFile(fullPath string) []string {
	data, readErr := os.ReadFile(fullPath)
	if readErr != nil {
		return nil
	}
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil
	}
	var refs []string
	collectPromptRefsFromNode(raw, &refs)
	return refs
}

func collectPromptRefsFromNode(v interface{}, refs *[]string) {
	switch node := v.(type) {
	case map[string]interface{}:
		for key, val := range node {
			switch key {
			case "prompt", "instruction_template":
				if s, ok := val.(string); ok && s != "" {
					*refs = append(*refs, s)
				}
			default:
				collectPromptRefsFromNode(val, refs)
			}
		}
	case []interface{}:
		for _, item := range node {
			collectPromptRefsFromNode(item, refs)
		}
	}
}
