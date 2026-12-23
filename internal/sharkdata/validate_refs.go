package sharkdata

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	yaml "gopkg.in/yaml.v3"
)

// bundleManifest is the decoded form of manifest.yaml. It declares the
// bundle's structural intent (prompt namespaces, shared allowlist, skills) for
// the cross-entity validators. It has no runtime effect: the dispatch/render
// path never reads it.
type bundleManifest struct {
	PromptNamespaces struct {
		Entities []string `yaml:"entities"`
		Shared   string   `yaml:"shared"`
		Partials string   `yaml:"partials"`
	} `yaml:"prompt_namespaces"`
	SharedPromptAllowlist []string `yaml:"shared_prompt_allowlist"`
	Skills                []struct {
		Name      string `yaml:"name"`
		Ownership string `yaml:"ownership"`
	} `yaml:"skills"`
}

const (
	sharkAttackCouncilRoot       = "docs/council"
	sharkAttackCouncilInboxRoot  = "docs/council/inbox"
	sharkAttackEscalationTrigger = "docs/product/escalation_triggers.md"
)

var rosterIDRegexp = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)

type sharkAttackRoster struct {
	Team          string                    `yaml:"team"`
	Chair         string                    `yaml:"chair"`
	MemoryRoot    string                    `yaml:"memory_root"`
	Communication sharkAttackCommunication  `yaml:"communication"`
	Escalation    sharkAttackEscalation     `yaml:"escalation"`
	Members       []sharkAttackRosterMember `yaml:"members"`
}

type sharkAttackCommunication struct {
	InboxRoot            string `yaml:"inbox_root"`
	AcknowledgeAfterRead bool   `yaml:"acknowledge_after_read"`
	RetainDecisions      bool   `yaml:"retain_decisions"`
}

type sharkAttackEscalation struct {
	TriggersFile string `yaml:"triggers_file"`
	Route        string `yaml:"route"`
}

type sharkAttackRosterMember struct {
	ID                string                 `yaml:"id"`
	Role              string                 `yaml:"role"`
	Responsibilities  []string               `yaml:"responsibilities"`
	Persona           string                 `yaml:"persona"`
	ModelTier         string                 `yaml:"model_tier"`
	CapabilityProfile string                 `yaml:"capability_profile"`
	Requirements      map[string]interface{} `yaml:"requirements"`
}

// sharkAttackValidCapabilityProfiles is the additive, provider-neutral
// capability_profile enum (REQ-F-014/D-008). It grants no selection, claim,
// or status authority and maps to no provider.
var sharkAttackValidCapabilityProfiles = map[string]struct{}{
	"fast": {}, "balanced": {}, "deep": {},
}

// validateSharkAttackRoster checks the structural contract of the optional
// shark-attack roster. The roster describes a protocol; Shark's workflow,
// selection, and claim services remain the authority for operational actions.
func validateSharkAttackRoster(dataRoot string, manifest *bundleManifest, report *ValidationReport) {
	data, rosterPath, found, err := loadSharkAttackRosterData(dataRoot)
	if err != nil {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("inspect roster: %v", err))
		return
	}
	if !found {
		if manifestDeclaresSkill(manifest, "shark-attack") {
			report.AddIssue(IssueLevelError, sharkAttackRosterPath, "shark-attack manifest entry requires roster-schema.yaml")
		}
		return
	}

	raw, roster, ok := decodeSharkAttackRoster(data, rosterPath, report)
	if !ok {
		return
	}
	validateRosterFields(raw, rosterPath, report)
	validateRosterSemanticRules(dataRoot, rosterPath, roster, report)
}

func loadSharkAttackRosterData(dataRoot string) ([]byte, string, bool, error) {
	rosterFile, rosterPath, found, err := resolveEffectiveSharkAttackRoster(dataRoot)
	if err != nil || !found {
		return nil, rosterPath, found, err
	}
	data, err := os.ReadFile(rosterFile)
	if err != nil {
		return nil, rosterPath, true, err
	}
	return data, rosterPath, true, nil
}

func resolveEffectiveSharkAttackRoster(dataRoot string) (string, string, bool, error) {
	paths := []string{"overrides/" + sharkAttackRosterPath, sharkAttackRosterPath}
	for _, rosterPath := range paths {
		rosterFile := filepath.Join(dataRoot, filepath.FromSlash(rosterPath))
		info, err := os.Lstat(rosterFile)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return rosterFile, rosterPath, false, fmt.Errorf("symlinks are not allowed")
			}
			return rosterFile, rosterPath, true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return rosterFile, rosterPath, false, err
		}
	}
	return "", sharkAttackRosterPath, false, nil
}

func decodeSharkAttackRoster(data []byte, rosterPath string, report *ValidationReport) (map[string]interface{}, sharkAttackRoster, bool) {
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("parse roster YAML: %v", err))
		return nil, sharkAttackRoster{}, false
	}
	if raw == nil {
		report.AddIssue(IssueLevelError, rosterPath, "roster must be a mapping")
		return nil, sharkAttackRoster{}, false
	}

	var roster sharkAttackRoster
	if err := yaml.Unmarshal(data, &roster); err != nil {
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("decode roster: %v", err))
		return nil, sharkAttackRoster{}, false
	}
	return raw, roster, true
}

func validateRosterSemanticRules(dataRoot, rosterPath string, roster sharkAttackRoster, report *ValidationReport) {
	if roster.Team != "shark-attack" {
		report.AddIssue(IssueLevelError, rosterPath, "team must equal \"shark-attack\"")
	}
	validateCanonicalRosterPath(roster.MemoryRoot, sharkAttackCouncilRoot, "memory_root", rosterPath, report)
	validateCanonicalRosterPath(roster.Communication.InboxRoot, sharkAttackCouncilInboxRoot, "communication.inbox_root", rosterPath, report)
	validateCanonicalRosterPath(roster.Escalation.TriggersFile, sharkAttackEscalationTrigger, "escalation.triggers_file", rosterPath, report)
	if strings.TrimSpace(roster.Chair) == "" {
		report.AddIssue(IssueLevelError, rosterPath, "chair is required")
	}
	if strings.TrimSpace(roster.Escalation.Route) == "" {
		report.AddIssue(IssueLevelError, rosterPath, "escalation.route is required")
	}
	if len(roster.Members) == 0 {
		report.AddIssue(IssueLevelError, rosterPath, "members must contain at least one member")
	}

	memberIDs := make(map[string]struct{}, len(roster.Members))
	for index, member := range roster.Members {
		validateRosterMember(dataRoot, rosterPath, index, member, memberIDs, report)
	}
	if chair := strings.TrimSpace(roster.Chair); chair != "" {
		if _, exists := memberIDs[chair]; !exists {
			report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("chair %q must reference a member id", chair))
		}
	}
}

func validateCanonicalRosterPath(actual, want, field, rosterPath string, report *ValidationReport) {
	value := filepath.ToSlash(filepath.Clean(strings.TrimSpace(actual)))
	switch {
	case value == "":
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s is required", field))
	case value != want:
		report.AddIssue(IssueLevelError, rosterPath, fmt.Sprintf("%s must equal %q", field, want))
	}
}

func isRosterID(value string) bool {
	return rosterIDRegexp.MatchString(value)
}

func manifestDeclaresSkill(manifest *bundleManifest, name string) bool {
	if manifest == nil {
		return false
	}
	for _, skill := range manifest.Skills {
		if skill.Name == name {
			return true
		}
	}
	return false
}

// loadBundleManifest reads and parses <dataRoot>/manifest.yaml. Returns
// (nil, nil) when the file is absent. Returns a non-nil error when the file is
// present but unreadable or unparseable.
func loadBundleManifest(dataRoot string) (*bundleManifest, error) {
	data, err := os.ReadFile(filepath.Join(dataRoot, "manifest.yaml"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var m bundleManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// validateCrossEntityPromptPrefix checks that each workflow file's prompt
// references stay within its own entity namespace, the shared namespace, or
// shared_prompt_allowlist.
func validateCrossEntityPromptPrefix(workflowDir string, manifest *bundleManifest, report *ValidationReport) {
	if _, err := os.Stat(workflowDir); err != nil {
		return
	}
	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		return
	}
	sharedPrefix, allowlist := sharedPrefixAndAllowlist(manifest)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		slug, ok := workflowSlugFromFilename(entry.Name())
		if !ok {
			continue
		}
		validateWorkflowFilePromptPrefixes(workflowDir, entry.Name(), slug, sharedPrefix, allowlist, report)
	}
}

func sharedPrefixAndAllowlist(manifest *bundleManifest) (string, []string) {
	sharedPrefix := "_shared/"
	if manifest == nil {
		return sharedPrefix, nil
	}
	if manifest.PromptNamespaces.Shared != "" {
		sharedPrefix = strings.TrimSuffix(manifest.PromptNamespaces.Shared, "/") + "/"
	}
	return sharedPrefix, manifest.SharedPromptAllowlist
}

func validateWorkflowFilePromptPrefixes(workflowDir, name, slug, sharedPrefix string, allowlist []string, report *ValidationReport) {
	refs := readPromptRefsFromFile(filepath.Join(workflowDir, name))
	expectedPrefix := slug + "/"
	yamlPath := "workflow/" + name
	for _, ref := range refs {
		if isPromptPrefixExempt(ref, expectedPrefix, sharedPrefix, allowlist) {
			continue
		}
		report.AddIssue(
			IssueLevelError,
			yamlPath,
			fmt.Sprintf("workflow %q references prompt %q: expected prefix %q or shared namespace %q",
				name, ref, expectedPrefix, sharedPrefix),
		)
	}
}

func isPromptPrefixExempt(ref, expectedPrefix, sharedPrefix string, allowlist []string) bool {
	if strings.HasPrefix(ref, expectedPrefix) || strings.HasPrefix(ref, sharedPrefix) {
		return true
	}
	for _, allowed := range allowlist {
		if ref == allowed {
			return true
		}
	}
	return false
}

// hostLocalTokens are literal substrings indicating a host-local path.
var hostLocalTokens = []string{"/home/", "/Users/", "~/.claude", "~/.codex", "~/.nvm"}

// absPathBinRE matches an absolute path ending in "codex" or "node".
var absPathBinRE = regexp.MustCompile(`(?:^|[\s"'\x60])(/[^\n\s"'\x60/]+(?:/[^\n\s"'\x60/]+)*/(?:codex|node)\b)`)

// validateHostLocalPaths flags host-local path tokens and absolute paths to
// codex/node binaries under agents/, prompts/, and skills/.
func validateHostLocalPaths(dataRoot string, report *ValidationReport) {
	for _, subdir := range []string{"agents", "prompts", "skills"} {
		root := filepath.Join(dataRoot, subdir)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		scanHostLocalPathsDir(dataRoot, root, report)
	}
}

func scanHostLocalPathsDir(dataRoot, root string, report *ValidationReport) {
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
		checkHostLocalContent(relTo(dataRoot, p), string(data), report)
		return nil
	})
}

func checkHostLocalContent(rel, content string, report *ValidationReport) {
	for _, token := range hostLocalTokens {
		if strings.Contains(content, token) {
			report.AddIssue(IssueLevelError, rel, fmt.Sprintf("contains host-local path token %q", token))
		}
	}
	seen := make(map[string]bool)
	for _, match := range absPathBinRE.FindAllStringSubmatch(content, -1) {
		if len(match) < 2 || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		report.AddIssue(IssueLevelError, rel, fmt.Sprintf("contains absolute path to host binary %q", match[1]))
	}
}

// validateUnreferencedPrompts emits a warning for any prompt file under
// <dataRoot>/prompts/ (excluding _partials/ and _extracted/) not referenced
// by any workflow YAML.
func validateUnreferencedPrompts(workflowDir, dataRoot string, manifest *bundleManifest, report *ValidationReport) {
	promptsDir := filepath.Join(dataRoot, "prompts")
	if _, err := os.Stat(promptsDir); err != nil {
		return
	}
	if _, err := os.Stat(workflowDir); err != nil {
		return
	}
	partialsPrefix := "_partials/"
	if manifest != nil && manifest.PromptNamespaces.Partials != "" {
		partialsPrefix = strings.TrimSuffix(manifest.PromptNamespaces.Partials, "/") + "/"
	}
	referencedSet := collectReferencedPromptSet(workflowDir)
	_ = filepath.Walk(promptsDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || isExtractedSidecar(p) || filepath.Ext(p) != ".md" {
			return err
		}
		checkUnreferencedPromptFile(promptsDir, p, partialsPrefix, referencedSet, report)
		return nil
	})
}

func collectReferencedPromptSet(workflowDir string) map[string]bool {
	promptRefs, _ := collectWorkflowPromptRefs(workflowDir)
	referencedSet := make(map[string]bool)
	for _, refs := range promptRefs {
		for _, ref := range refs {
			referencedSet[ref] = true
		}
	}
	return referencedSet
}

func checkUnreferencedPromptFile(promptsDir, p, partialsPrefix string, referencedSet map[string]bool, report *ValidationReport) {
	relPath, relErr := filepath.Rel(promptsDir, p)
	if relErr != nil {
		return
	}
	relPosix := filepath.ToSlash(relPath)
	if strings.HasPrefix(relPosix, partialsPrefix) || referencedSet[relPosix] {
		return
	}
	report.AddIssue(
		IssueLevelWarning,
		"prompts/"+relPosix,
		fmt.Sprintf("prompt %q is not referenced by any workflow YAML (shipped but never dispatched)", relPosix),
	)
}
