package sharkdata

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// IssueLevelError, IssueLevelWarning, IssueLevelInfo classify validation
// findings.
const (
	IssueLevelError   = "error"
	IssueLevelWarning = "warning"
	IssueLevelInfo    = "info"
)

// ValidationReport collects validation issues. An empty Issues slice means
// the tree passed.
type ValidationReport struct {
	Path   string
	Issues []ValidationIssue
}

// ValidationIssue is a single finding from Validate.
type ValidationIssue struct {
	Level   string // error | warning | info
	Path    string // path within shark-data/, posix slashes (may be "" for tree-wide)
	Message string
}

// AddIssue appends a finding to the report.
func (r *ValidationReport) AddIssue(level, p, message string) {
	r.Issues = append(r.Issues, ValidationIssue{
		Level:   level,
		Path:    p,
		Message: message,
	})
}

// HasErrors reports whether the report contains any error-level issues.
func (r *ValidationReport) HasErrors() bool {
	for _, issue := range r.Issues {
		if issue.Level == IssueLevelError {
			return true
		}
	}
	return false
}

// Validate runs a series of structural checks against <projectRoot>/shark-data/.
// Returns a non-nil ValidationReport describing every issue found; the
// report is empty (Issues == nil) when validation passes.
//
// Checks performed (F3/E9 scope):
//
//  1. shark-data/ exists and is a directory.
//  2. shark-data/workflow/*.yaml — every file is well-formed YAML and decodes
//     into a workflow.WorkflowConfig with the required minimum fields
//     (status_flow + special_statuses present).
//  3. shark-data/prompts/**/*.md — every {{include: <path>}} resolves
//     against the data root via the engine's IncludeResolver. Cycles and
//     depth-cap violations bubble up.
//  4. shark-data/skills/<skill>/SKILL.md — when present, frontmatter
//     parses as YAML.
//  5. No prompt or skill file references a path under shark-data/overrides/
//     that doesn't exist alongside a default — a missing default for an
//     override is suspicious (the override would never be the canonical).
//
// Future checks (out of scope here, see follow-up idea I-2026-05-10-06 —
// golden-output diff suite):
//   - render every prompt with a stub variable map and compare to a frozen
//     baseline.
//   - cross-check workflow YAML agent references against shark-data/agents/.
func Validate(projectRoot string) (*ValidationReport, error) {
	return ValidateAt(filepath.Join(projectRoot, SharkDataDirName))
}

// ValidateAt runs the same structural checks as Validate against an explicit
// content-bundle root (dataRoot), rather than assuming <projectRoot>/shark-data.
// This is the resolution-aware entry point used when shark_data_path selects a
// non-default or absolute bundle root. Validate delegates here with the default
// <projectRoot>/shark-data so existing behavior is unchanged.
func ValidateAt(dataRoot string) (*ValidationReport, error) {
	dest := dataRoot
	report := &ValidationReport{Path: dest}

	if info, err := os.Stat(dest); err != nil {
		report.AddIssue(IssueLevelError, "", fmt.Sprintf("%s does not exist or is unreadable: %v", dest, err))
		return report, nil
	} else if !info.IsDir() {
		report.AddIssue(IssueLevelError, "", fmt.Sprintf("%s is not a directory", dest))
		return report, nil
	}

	workflowDir := filepath.Join(dest, "workflow")
	validateWorkflowYAML(workflowDir, report)
	// E9 AC6: verify that agent_type and instruction_template references in
	// workflow YAML resolve to real files under shark-data/agents/,
	// shark-data/prompts/, and shark-data/skills/ respectively.
	validateWorkflowAgentRefs(workflowDir, dest, report)
	validateLegacyPromptNames(dest, report)
	validateLegacyInstructionLiterals(dest, report)
	// Prompt include validation uses IncludeDirectivePattern, shared with the
	// templates package resolver, to avoid a hard import cycle. The engine's
	// resolver is the source of truth at render time; this static pass is
	// purely a pre-flight catcher.
	validatePromptIncludes(dest, report)
	validateSkillFrontmatter(filepath.Join(dest, "skills"), report)

	// Lightweight bundle validators — pure file/string/YAML, no workflow
	// package import. Load the manifest once and share it across all four. A
	// present-but-unparseable manifest is itself a validation error; an absent
	// one (manifest == nil, err == nil) lets the validators use built-in defaults.
	manifest, manifestErr := loadBundleManifest(dest)
	if manifestErr != nil {
		report.AddIssue(IssueLevelError, "manifest.yaml", fmt.Sprintf("failed to load manifest: %v", manifestErr))
	}
	validateSharkAttackRoster(dest, manifest, report)
	validateCrossEntityPromptPrefix(workflowDir, manifest, report)
	validateHostLocalPaths(dest, report)
	validateUnreferencedPrompts(workflowDir, dest, manifest, report)

	return report, nil
}

// isExtractedSidecar reports whether path lies inside an `_extracted/`
// directory. These directories hold F1 migration scaffolding (capture notes
// of the original skill craft) — they are kept for reference but are NOT
// canonical, shipped content. The skill-purity gate must skip them so a
// malformed scaffolding sidecar never fails validation (E32-F04 AC-10).
func isExtractedSidecar(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == "_extracted" {
			return true
		}
	}
	return false
}

// reportWalkError records a filesystem walk failure as an error-level issue
// and skips unreadable directories so validation continues scanning the rest
// of the bundle instead of silently returning a clean result.
func reportWalkError(dataRoot, p string, info os.FileInfo, walkErr error, report *ValidationReport) error {
	report.AddIssue(IssueLevelError, relTo(dataRoot, p), fmt.Sprintf("walk: %v", walkErr))
	if info != nil && info.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

// walkInstructionFiles visits every non-extracted .md and .tmpl file under
// each existing subdir of dataRoot, reporting walk and read failures instead
// of discarding them.
func walkInstructionFiles(dataRoot string, subdirs []string, report *ValidationReport, visit func(rel, content string)) {
	for _, subdir := range subdirs {
		root := filepath.Join(dataRoot, subdir)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		// Callbacks report every error as an issue and return only nil or SkipDir.
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return reportWalkError(dataRoot, p, info, err, report)
			}
			if info.IsDir() || isExtractedSidecar(p) {
				return nil
			}
			if ext := filepath.Ext(p); ext != ".md" && ext != ".tmpl" {
				return nil
			}
			rel := relTo(dataRoot, p)
			data, readErr := os.ReadFile(p)
			if readErr != nil {
				report.AddIssue(IssueLevelError, rel, fmt.Sprintf("read: %v", readErr))
				return nil
			}
			visit(rel, string(data))
			return nil
		})
	}
}
