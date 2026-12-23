package sharkdata

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	yaml "gopkg.in/yaml.v3"
)

// IncludeDirectivePattern matches `{{include: <path>}}` or
// `{{augment: <path>}}` directives. Shared with internal/templates so static
// validation and render-time resolution use the same pattern.
var IncludeDirectivePattern = regexp.MustCompile(`\{\{\s*(include|augment)\s*:\s*([^}\s]+(?:\s+[^}\s]+)*?)\s*\}\}`)

var legacyStatusLiteralPattern = regexp.MustCompile(`\bready_for_[A-Za-z0-9_]+\b|\bin_[A-Za-z0-9_]+\b`)

const sharkAttackRosterPath = "skills/shark-attack/context/roster-schema.yaml"

func validateLegacyPromptNames(dataRoot string, report *ValidationReport) {
	promptsDir := filepath.Join(dataRoot, "prompts")
	if _, err := os.Stat(promptsDir); err != nil {
		return
	}
	_ = filepath.Walk(promptsDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || isExtractedSidecar(p) || filepath.Ext(p) != ".md" {
			return err
		}
		rel := relTo(dataRoot, p)
		base := filepath.Base(p)
		if strings.HasPrefix(base, "ready_for_") || isLegacyPromptInFilename(rel, base) {
			report.AddIssue(IssueLevelError, rel, "prompt filename uses removed legacy status language")
		}
		return nil
	})
}

func isLegacyPromptInFilename(rel, base string) bool {
	if !strings.HasPrefix(base, "in_") {
		return false
	}
	return filepath.ToSlash(rel) != "prompts/tech_debt/in_progress.md"
}

func validateLegacyInstructionLiterals(dataRoot string, report *ValidationReport) {
	canonicalQuestionSteps := canonicalQuestionStepLiterals(dataRoot)
	for _, subdir := range []string{"agents", "prompts", "skills"} {
		root := filepath.Join(dataRoot, subdir)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		scanLegacyInstructionDir(dataRoot, root, canonicalQuestionSteps, report)
	}
}

func scanLegacyInstructionDir(dataRoot, root string, canonicalQuestionSteps map[string]bool, report *ValidationReport) {
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || isExtractedSidecar(p) {
			return err
		}
		ext := filepath.Ext(p)
		if ext != ".md" && ext != ".tmpl" {
			return nil
		}
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			report.AddIssue(IssueLevelError, relTo(dataRoot, p), fmt.Sprintf("read: %v", readErr))
			return nil
		}
		rel := relTo(dataRoot, p)
		for _, literal := range legacyInstructionLiterals(rel, string(data), canonicalQuestionSteps) {
			report.AddIssue(
				IssueLevelError,
				rel,
				fmt.Sprintf("instruction contains removed legacy status literal %q", literal),
			)
		}
		return nil
	})
}

// canonicalQuestionStepLiterals returns the current Question workflow step
// names. Question's ready_for_resolution state is canonical, despite matching
// the legacy-status pattern that remains invalid for task and feature flows.
func canonicalQuestionStepLiterals(dataRoot string) map[string]bool {
	data, err := os.ReadFile(filepath.Join(dataRoot, "workflow", "question.yaml"))
	if err != nil {
		return nil
	}
	var wf struct {
		Steps map[string]yaml.Node `yaml:"steps"`
	}
	if err := yaml.Unmarshal(data, &wf); err != nil {
		return nil
	}
	steps := make(map[string]bool, len(wf.Steps))
	for step := range wf.Steps {
		steps[step] = true
	}
	return steps
}

func legacyInstructionLiterals(rel, content string, canonicalQuestionSteps map[string]bool) []string {
	matches := legacyStatusLiteralPattern.FindAllString(content, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if canonicalQuestionSteps[match] || (match == "in_progress" && isTechDebtScopedPath(rel)) || seen[match] {
			continue
		}
		seen[match] = true
		out = append(out, match)
	}
	return out
}

// isTechDebtScopedPath reports whether rel lives under the tech-debt namespace
// (a `tech_debt` or `tech-debt` path segment). Used to exempt the canonical
// `in_progress` status from the legacy-literal scan.
func isTechDebtScopedPath(rel string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg == "tech_debt" || seg == "tech-debt" {
			return true
		}
	}
	return false
}

func validatePromptIncludes(dataRoot string, report *ValidationReport) {
	promptsDir := filepath.Join(dataRoot, "prompts")
	if _, err := os.Stat(promptsDir); err != nil {
		return
	}
	_ = filepath.Walk(promptsDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || isExtractedSidecar(p) {
			return err
		}
		ext := filepath.Ext(p)
		if ext != ".md" && ext != ".tmpl" {
			return nil
		}
		validatePromptIncludeFile(dataRoot, p, report)
		return nil
	})
}

func validatePromptIncludeFile(dataRoot, filePath string, report *ValidationReport) {
	rel := relTo(dataRoot, filePath)
	data, err := os.ReadFile(filePath)
	if err != nil {
		report.AddIssue(IssueLevelError, rel, fmt.Sprintf("read: %v", err))
		return
	}
	for _, m := range IncludeDirectivePattern.FindAllStringSubmatch(string(data), -1) {
		if len(m) != 3 {
			continue
		}
		validateIncludeTarget(dataRoot, rel, strings.TrimSpace(m[2]), report)
	}
}

func validateIncludeTarget(dataRoot, rel, target string, report *ValidationReport) {
	if target == "" {
		report.AddIssue(IssueLevelError, rel, "empty include path")
		return
	}
	if filepath.IsAbs(target) {
		report.AddIssue(IssueLevelError, rel, fmt.Sprintf("absolute include path %q (must be relative to data root)", target))
		return
	}
	if strings.Contains(target, "..") {
		report.AddIssue(IssueLevelError, rel, fmt.Sprintf("include path %q contains '..' (rejected)", target))
		return
	}
	osTarget := filepath.FromSlash(target)
	defaultPath := filepath.Join(dataRoot, osTarget)
	overridePath := filepath.Join(dataRoot, "overrides", osTarget)
	defaultExists := fileExists(defaultPath)
	overrideExists := fileExists(overridePath)
	if !defaultExists && !overrideExists {
		report.AddIssue(
			IssueLevelError,
			rel,
			fmt.Sprintf("include %q resolves to neither %s nor %s", target, defaultPath, overridePath),
		)
		return
	}
	if !defaultExists && overrideExists {
		report.AddIssue(
			IssueLevelWarning,
			rel,
			fmt.Sprintf("include %q has only an override file (no canonical default); upgrade may not refresh as expected", target),
		)
	}
}

func validateSkillFrontmatter(skillsDir string, report *ValidationReport) {
	if _, err := os.Stat(skillsDir); err != nil {
		return
	}
	dataRoot := filepath.Dir(skillsDir)
	_ = filepath.Walk(skillsDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || isExtractedSidecar(p) || filepath.Base(p) != "SKILL.md" {
			return err
		}
		validateSkillFrontmatterFile(dataRoot, p, report)
		return nil
	})
}

func validateSkillFrontmatterFile(dataRoot, filePath string, report *ValidationReport) {
	skillRelPath := relTo(dataRoot, filePath)
	data, err := os.ReadFile(filePath)
	if err != nil {
		report.AddIssue(IssueLevelError, skillRelPath, fmt.Sprintf("read: %v", err))
		return
	}
	s := string(data)
	if !strings.HasPrefix(s, "---\n") && !strings.HasPrefix(s, "---\r\n") {
		report.AddIssue(IssueLevelInfo, skillRelPath, "no frontmatter (skill router skills are allowed to omit it)")
		return
	}
	body := s[strings.Index(s, "\n")+1:]
	closeIdx := strings.Index(body, "\n---")
	if closeIdx < 0 {
		report.AddIssue(IssueLevelError, skillRelPath, "frontmatter opened with --- but never closed")
		return
	}
	validateSkillFrontmatterYAML(skillRelPath, filepath.Base(filepath.Dir(filePath)), body[:closeIdx], report)
}

func validateSkillFrontmatterYAML(skillRelPath, dirSlug, frontmatter string, report *ValidationReport) {
	var raw map[string]interface{}
	if err := yaml.Unmarshal([]byte(frontmatter), &raw); err != nil {
		// Frontmatter on skill files is informational — the engine strips it
		// before rendering. Surface strict-YAML failures as warnings only.
		report.AddIssue(IssueLevelWarning, skillRelPath, fmt.Sprintf("frontmatter is not strict YAML: %v (informational only; engine strips frontmatter at render time)", err))
		return
	}
	if raw == nil {
		return
	}
	// Legacy key: skill_name was replaced by name:.
	if _, hasLegacy := raw["skill_name"]; hasLegacy {
		report.AddIssue(IssueLevelError, skillRelPath, fmt.Sprintf("legacy `skill_name:` key; use `name: %s`", dirSlug))
	}
	if nameVal, hasName := raw["name"]; hasName {
		validateSkillNameField(skillRelPath, dirSlug, nameVal, report)
	}
}

func validateSkillNameField(skillRelPath, dirSlug string, nameVal interface{}, report *ValidationReport) {
	nameStr, ok := nameVal.(string)
	switch {
	case !ok:
		report.AddIssue(IssueLevelError, skillRelPath, "skill `name:` must be a string")
	case nameStr != dirSlug:
		report.AddIssue(IssueLevelError, skillRelPath, fmt.Sprintf("skill `name:` %q must equal directory slug %q", nameStr, dirSlug))
	}
}

func validateRosterMember(dataRoot, rosterPath string, index int, member sharkAttackRosterMember, memberIDs map[string]struct{}, report *ValidationReport) {
	memberPath := fmt.Sprintf("members[%d]", index)
	id := strings.TrimSpace(member.ID)
	if !isRosterID(id) {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.id must be a lowercase hyphenated identifier", memberPath))
	} else if _, exists := memberIDs[id]; exists {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.id duplicates member %q", memberPath, id))
	} else {
		memberIDs[id] = struct{}{}
	}
	if strings.TrimSpace(member.Role) == "" {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.role is required", memberPath))
	}
	validateRosterMemberResponsibilities(rosterPath, memberPath, member.Responsibilities, report)
	validateRosterMemberPersona(dataRoot, rosterPath, memberPath, member.Persona, report)
	validateRosterMemberTierAndProfile(rosterPath, memberPath, member, report)
}

func validateRosterMemberResponsibilities(rosterPath, memberPath string, responsibilities []string, report *ValidationReport) {
	if len(responsibilities) == 0 {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.responsibilities must not be empty", memberPath))
		return
	}
	for i, responsibility := range responsibilities {
		if strings.TrimSpace(responsibility) == "" {
			report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.responsibilities[%d] must not be empty", memberPath, i))
		}
	}
}

func validateRosterMemberPersona(dataRoot, rosterPath, memberPath, rawPersona string, report *ValidationReport) {
	persona := strings.TrimSpace(rawPersona)
	if persona == "" {
		return
	}
	if !isRosterID(persona) {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.persona must be a lowercase hyphenated identifier", memberPath))
		return
	}
	if !fileExists(filepath.Join(dataRoot, "agents", persona+".md")) {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.persona %q does not resolve to an embedded persona", memberPath, persona))
	}
}

func validateRosterMemberTierAndProfile(rosterPath, memberPath string, member sharkAttackRosterMember, report *ValidationReport) {
	if member.ModelTier != "" {
		if strings.TrimSpace(member.ModelTier) == "" {
			report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.model_tier must not be blank when present", memberPath))
		} else {
			// model_tier is deprecated (REQ-F-014/D-008): warn, never error.
			report.AddIssue(IssueLevelWarning, rosterPath, fmt.Sprintf("%s.model_tier is deprecated; use capability_profile instead (model_tier produces no provider mapping)", memberPath))
		}
	}
	if profile := strings.TrimSpace(member.CapabilityProfile); member.CapabilityProfile != "" && profile == "" {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.capability_profile must not be blank when present", memberPath))
	} else if profile != "" {
		if _, ok := sharkAttackValidCapabilityProfiles[profile]; !ok {
			report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s.capability_profile must be one of fast, balanced, deep (got %q)", memberPath, profile))
		}
	}
}

func validateRosterFields(raw map[string]interface{}, rosterPath string, report *ValidationReport) {
	allowedTop := map[string]struct{}{
		"team": {}, "chair": {}, "memory_root": {}, "communication": {}, "escalation": {}, "members": {},
	}
	requiredTop := []string{"team", "chair", "memory_root", "communication", "escalation", "members"}
	checkAllowedAndRequiredFields(raw, "", allowedTop, requiredTop, rosterPath, report)
	validateRosterNestedFields(raw["communication"], "communication",
		map[string]struct{}{"inbox_root": {}, "acknowledge_after_read": {}, "retain_decisions": {}},
		[]string{"inbox_root", "acknowledge_after_read", "retain_decisions"}, rosterPath, report)
	validateRosterNestedFields(raw["escalation"], "escalation",
		map[string]struct{}{"triggers_file": {}, "route": {}},
		[]string{"triggers_file", "route"}, rosterPath, report)
	validateRosterMemberFields(raw["members"], rosterPath, report)
}

func validateRosterMemberFields(rawMembers interface{}, rosterPath string, report *ValidationReport) {
	members, ok := rawMembers.([]interface{})
	if !ok {
		return
	}
	allowed := map[string]struct{}{
		"id": {}, "role": {}, "responsibilities": {}, "persona": {},
		"model_tier": {}, "capability_profile": {}, "requirements": {},
	}
	required := []string{"id", "role", "responsibilities"}
	for index, value := range members {
		member, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		checkAllowedAndRequiredFields(member, fmt.Sprintf("members[%d].", index), allowed, required, rosterPath, report)
	}
}

func validateRosterNestedFields(value interface{}, prefix string, allowed map[string]struct{}, required []string, rosterPath string, report *ValidationReport) {
	fields, ok := value.(map[string]interface{})
	if !ok {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s must be a mapping", prefix))
		return
	}
	checkAllowedAndRequiredFields(fields, prefix+".", allowed, required, rosterPath, report)
}

func checkAllowedAndRequiredFields(fields map[string]interface{}, prefix string, allowed map[string]struct{}, required []string, rosterPath string, report *ValidationReport) {
	for field := range fields {
		if _, permitted := allowed[field]; !permitted {
			report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s%s is not a supported roster field", prefix, field))
		}
	}
	for _, field := range required {
		if _, exists := fields[field]; !exists {
			report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s%s is required", prefix, field))
		}
	}
}
