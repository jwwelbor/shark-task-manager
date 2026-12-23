package keys

import (
	"fmt"
	"regexp"
	"strings"
)

// EntityType represents the type of entity identified from a key.
type EntityType string

const (
	// EntityTypeEpic identifies an epic key (e.g., E07, E07-user-management)
	EntityTypeEpic EntityType = "epic"

	// EntityTypeFeature identifies a feature key (e.g., E07-F01, F01, E07-F01-auth)
	EntityTypeFeature EntityType = "feature"

	// EntityTypeTask identifies a task key (e.g., T-E07-F01-001, E07-F01-001)
	EntityTypeTask EntityType = "task"

	// EntityTypeBug identifies a bug key (e.g., B001, B42, B1)
	EntityTypeBug EntityType = "bug"

	// EntityTypeChange identifies a change-card key (e.g., CC-001, CC001, C001)
	EntityTypeChange EntityType = "change"

	// EntityTypeSprint identifies a sprint key (e.g., S001, S024, S999).
	// Sprint keys are strict 3-digit zero-padded — S1 / S0001 / SPRINT-1 are
	// not sprint keys.
	EntityTypeSprint EntityType = "sprint"

	// EntityTypeQuestion identifies a question key in the closed Q001-Q999 domain.
	EntityTypeQuestion EntityType = "question"

	// EntityTypeTechDebt identifies a tech-debt key (e.g., TD-001).
	EntityTypeTechDebt EntityType = "tech_debt"

	// EntityTypeIdea identifies an idea key (e.g., I-2026-01-01-01).
	EntityTypeIdea EntityType = "idea"

	// EntityTypeUnknown indicates the key format could not be recognized
	EntityTypeUnknown EntityType = "unknown"
)

// ParsedKey contains the decomposed components of an entity key.
type ParsedKey struct {
	// Raw is the original input string before any processing
	Raw string

	// Normalized is the canonical uppercase form without slug.
	// For tasks, this includes the T- prefix.
	// Examples: "E07", "E07-F01", "T-E07-F01-001"
	Normalized string

	// EntityType is the detected entity type
	EntityType EntityType

	// EpicNum is the numeric part of the epic key (e.g., "07" from E07).
	// Empty for feature-suffix-only keys like "F01".
	EpicNum string

	// FeatureNum is the numeric part of the feature key (e.g., "01" from F01).
	// Empty for epic-only keys.
	FeatureNum string

	// TaskNum is the numeric part of the task number (e.g., "001").
	// Empty for non-task keys.
	TaskNum string

	// BugNum is the numeric part of the bug key (e.g., "001" from B001).
	// Empty for non-bug keys.
	BugNum string

	// ChangeNum is the numeric part of the change-card key (e.g., "001" from CC-001).
	// Empty for non-change keys.
	ChangeNum string

	// SprintNum is the numeric part of the sprint key (e.g., "024" from S024).
	// Always 3 digits when populated. Empty for non-sprint keys.
	SprintNum string

	// QuestionNum is the numeric part of a question key (e.g., "001" from Q001).
	// It is populated only for the closed Q001-Q999 key domain.
	QuestionNum string

	// TechDebtNum is the 3-digit numeric part of a tech-debt key (e.g., "001" from TD-001).
	// Empty for non-tech-debt keys.
	TechDebtNum string

	// IdeaDate is the YYYY-MM-DD date part of an idea key (e.g., "2026-01-01" from I-2026-01-01-01).
	// Empty for non-idea keys.
	IdeaDate string

	// IdeaNum is the 2-digit sequence number of an idea key (e.g., "01" from I-2026-01-01-01).
	// Empty for non-idea keys.
	IdeaNum string

	// Slug is the optional human-readable suffix (e.g., "user-management" from E07-user-management).
	// Empty if no slug is present. Stored in lowercase.
	Slug string
}

// Compiled regex patterns for slug-aware key parsing.
// These extend the base patterns in validation.go with optional slug support.
var (
	// epicSlugPattern matches E## with optional slug: E07, E07-user-management, E07-2fa-login
	epicSlugPattern = regexp.MustCompile(`^E(\d{2})(?:-([A-Z0-9]+(?:-[A-Z0-9]+)*))?$`)

	// featureFullSlugPattern matches E##-F## with optional slug: E07-F01, E07-F01-auth-module, E07-F01-2fa
	featureFullSlugPattern = regexp.MustCompile(`^E(\d{2})-F(\d{2})(?:-([A-Z0-9]+(?:-[A-Z0-9]+)*))?$`)

	// featureSuffixSlugPattern matches F## with optional slug: F01, F01-some-feature, F01-2fa
	featureSuffixSlugPattern = regexp.MustCompile(`^F(\d{2})(?:-([A-Z0-9]+(?:-[A-Z0-9]+)*))?$`)

	// taskFullSlugPattern matches T-E##-F##-### with optional slug: T-E07-F01-001, T-E07-F01-001-impl-jwt, T-E07-F01-001-2fa
	taskFullSlugPattern = regexp.MustCompile(`^T-E(\d{2})-F(\d{2})-(\d{3})(?:-([A-Z0-9]+(?:-[A-Z0-9]+)*))?$`)

	// taskShortSlugPattern matches E##-F##-### with optional slug: E07-F01-001, E07-F01-001-impl-jwt, E07-F01-001-2fa
	taskShortSlugPattern = regexp.MustCompile(`^E(\d{2})-F(\d{2})-(\d{3})(?:-([A-Z0-9]+(?:-[A-Z0-9]+)*))?$`)

	// bugVariablePattern matches B followed by 1+ digits (variable): B1, B42, B001, B1000
	bugVariablePattern = regexp.MustCompile(`^B(\d+)$`)

	// changeVariablePattern matches accepted change-card key aliases: CC-001,
	// CC001, C001, C1, C1000.
	changeVariablePattern = regexp.MustCompile(`^C{1,2}-?(\d+)$`)

	// sprintKeyPattern matches S followed by exactly 3 digits (strict): S001, S024, S999.
	// Unlike bug/change patterns, sprint keys are intentionally fixed-width to keep
	// `S###` visually distinct from sprint-related text (e.g., "S1" stays unknown).
	sprintKeyPattern = regexp.MustCompile(`^S(\d{3})$`)

	// questionKeyPattern matches the strict ASCII Q001-Q999 domain. It deliberately
	// has no optional slug and Parse never trims its input.
	questionKeyPattern = regexp.MustCompile(`^Q([0-9]{3})$`)
)

// KeyService provides centralized entity key parsing and normalization.
// It consolidates all key-related logic that was previously scattered across
// validation.go, helper functions in CLI commands, and the scope interpreter.
type KeyService struct{}

// NewKeyService creates a new KeyService instance.
func NewKeyService() *KeyService {
	return &KeyService{}
}

// Parse detects the entity type and extracts all components from any key format.
// It handles all supported formats including slugged keys.
//
// Supported formats:
//
//	Epic:      E07, e07, E07-user-management, E07-2fa-login
//	Feature:   E07-F01, F01, e07-f01, E07-F01-auth, F01-2fa
//	Task:      T-E07-F01-001, E07-F01-001, e07-f01-001, E07-F01-001-2fa
//	TechDebt:  TD-001, td-001
//	Idea:      I-2026-01-01-01, i-2026-01-01-01
//
// For unrecognized formats, returns a ParsedKey with EntityType == EntityTypeUnknown.
func (ks *KeyService) Parse(key string) ParsedKey {
	if key == "" {
		return ParsedKey{Raw: key, EntityType: EntityTypeUnknown}
	}
	upper := strings.ToUpper(key)
	// Try hierarchical patterns first (taskFull > taskShort > featureFull > featureSuffix > epic).
	if parsed, ok := parseHierarchicalKey(key, upper); ok {
		return parsed
	}
	if parsed, ok := parseStandaloneKey(key, upper); ok {
		return parsed
	}
	return ParsedKey{Raw: key, EntityType: EntityTypeUnknown}
}

func newTaskParsedKey(raw string, m []string) ParsedKey {
	return ParsedKey{
		Raw:        raw,
		EntityType: EntityTypeTask,
		EpicNum:    m[1],
		FeatureNum: m[2],
		TaskNum:    m[3],
		Slug:       toLowerSlug(m[4]),
		Normalized: fmt.Sprintf("T-E%s-F%s-%s", m[1], m[2], m[3]),
	}
}

func parseHierarchicalKey(raw, upper string) (ParsedKey, bool) {
	if m := taskFullSlugPattern.FindStringSubmatch(upper); m != nil {
		return newTaskParsedKey(raw, m), true
	}
	if m := taskShortSlugPattern.FindStringSubmatch(upper); m != nil {
		return newTaskParsedKey(raw, m), true
	}
	if m := featureFullSlugPattern.FindStringSubmatch(upper); m != nil {
		return ParsedKey{
			Raw: raw, EntityType: EntityTypeFeature,
			EpicNum: m[1], FeatureNum: m[2], Slug: toLowerSlug(m[3]),
			Normalized: fmt.Sprintf("E%s-F%s", m[1], m[2]),
		}, true
	}
	if m := featureSuffixSlugPattern.FindStringSubmatch(upper); m != nil {
		return ParsedKey{
			Raw: raw, EntityType: EntityTypeFeature,
			FeatureNum: m[1], Slug: toLowerSlug(m[2]),
			Normalized: fmt.Sprintf("F%s", m[1]),
		}, true
	}
	if m := epicSlugPattern.FindStringSubmatch(upper); m != nil {
		return ParsedKey{
			Raw: raw, EntityType: EntityTypeEpic,
			EpicNum: m[1], Slug: toLowerSlug(m[2]),
			Normalized: fmt.Sprintf("E%s", m[1]),
		}, true
	}
	return ParsedKey{}, false
}

func parseStandaloneKey(raw, upper string) (ParsedKey, bool) {
	if m := bugVariablePattern.FindStringSubmatch(upper); m != nil {
		return ParsedKey{Raw: raw, EntityType: EntityTypeBug, BugNum: m[1], Normalized: fmt.Sprintf("B%s", m[1])}, true
	}
	if m := changeVariablePattern.FindStringSubmatch(upper); m != nil {
		normalized, _ := NormalizeChangeKey(upper)
		return ParsedKey{Raw: raw, EntityType: EntityTypeChange, ChangeNum: m[1], Normalized: normalized}, true
	}
	if m := sprintKeyPattern.FindStringSubmatch(upper); m != nil {
		return ParsedKey{Raw: raw, EntityType: EntityTypeSprint, SprintNum: m[1], Normalized: fmt.Sprintf("S%s", m[1])}, true
	}
	if m := questionKeyPattern.FindStringSubmatch(upper); m != nil && m[1] != "000" {
		return ParsedKey{Raw: raw, EntityType: EntityTypeQuestion, QuestionNum: m[1], Normalized: fmt.Sprintf("Q%s", m[1])}, true
	}
	if techDebtKeyPattern.MatchString(upper) {
		return ParsedKey{Raw: raw, EntityType: EntityTypeTechDebt, TechDebtNum: upper[3:], Normalized: upper}, true
	}
	if ideaKeyPattern.MatchString(upper) {
		return ParsedKey{Raw: raw, EntityType: EntityTypeIdea, IdeaDate: upper[2:12], IdeaNum: upper[13:], Normalized: upper}, true
	}
	return ParsedKey{}, false
}

// DetectEntityType returns the entity type for a key without full parsing.
// This is a convenience method equivalent to Parse(key).EntityType.
//
// Returns EntityTypeUnknown for unrecognized formats.
func (ks *KeyService) DetectEntityType(key string) EntityType {
	return ks.Parse(key).EntityType
}

// Normalize converts any key to its canonical uppercase form without slug.
// For task keys, the T- prefix is always included.
//
// Examples:
//
//	e07              -> E07
//	e07-f01          -> E07-F01
//	e07-f01-001      -> T-E07-F01-001
//	E07-F01-001-slug -> T-E07-F01-001
//	e07-user-mgmt    -> E07
//	f01              -> F01
//	hello            -> HELLO (unknown keys are uppercased)
//	""               -> ""
func (ks *KeyService) Normalize(key string) string {
	if key == "" {
		return ""
	}

	parsed := ks.Parse(key)
	if parsed.EntityType == EntityTypeUnknown {
		// For unknown keys, just uppercase the whole thing
		return strings.ToUpper(key)
	}
	return parsed.Normalized
}

// IsValid checks if a key is valid for any entity type.
// Returns true for epic, feature, or task keys (including slugged variants).
func (ks *KeyService) IsValid(key string) bool {
	return ks.Parse(key).EntityType != EntityTypeUnknown
}

// Format formats a ParsedKey back into the canonical string form.
// The result contains only the numeric parts (no slug).
//
// Examples:
//
//	{EntityTypeEpic, EpicNum: "07"}                           -> "E07"
//	{EntityTypeFeature, EpicNum: "07", FeatureNum: "01"}      -> "E07-F01"
//	{EntityTypeFeature, FeatureNum: "01"}                     -> "F01"
//	{EntityTypeTask, EpicNum: "07", FeatureNum: "01", TaskNum: "001"} -> "T-E07-F01-001"
//	{EntityTypeUnknown}                                       -> ""
func (ks *KeyService) Format(parsed ParsedKey) string {
	if formatted, ok := formatHierarchicalKey(parsed); ok {
		return formatted
	}
	return formatStandaloneKey(parsed)
}

func formatHierarchicalKey(parsed ParsedKey) (string, bool) {
	switch parsed.EntityType {
	case EntityTypeEpic:
		return fmt.Sprintf("E%s", parsed.EpicNum), true
	case EntityTypeFeature:
		if parsed.EpicNum != "" {
			return fmt.Sprintf("E%s-F%s", parsed.EpicNum, parsed.FeatureNum), true
		}
		return fmt.Sprintf("F%s", parsed.FeatureNum), true
	case EntityTypeTask:
		return fmt.Sprintf("T-E%s-F%s-%s", parsed.EpicNum, parsed.FeatureNum, parsed.TaskNum), true
	default:
		return "", false
	}
}

func formatStandaloneKey(parsed ParsedKey) string {
	switch parsed.EntityType {
	case EntityTypeBug:
		return fmt.Sprintf("B%s", parsed.BugNum)
	case EntityTypeChange:
		return formatChangeKey(parsed.ChangeNum)
	case EntityTypeSprint:
		return fmt.Sprintf("S%s", parsed.SprintNum)
	case EntityTypeQuestion:
		return fmt.Sprintf("Q%s", parsed.QuestionNum)
	case EntityTypeTechDebt:
		return formatTechDebtKey(parsed.TechDebtNum)
	case EntityTypeIdea:
		return formatIdeaKey(parsed.IdeaDate, parsed.IdeaNum)
	default:
		return ""
	}
}

func formatChangeKey(changeNum string) string {
	if changeNum == "" {
		return ""
	}
	normalized, err := NormalizeChangeKey("C" + changeNum)
	if err != nil {
		return ""
	}
	return normalized
}

func formatTechDebtKey(num string) string {
	if num == "" {
		return ""
	}
	return fmt.Sprintf("TD-%s", num)
}

func formatIdeaKey(date, num string) string {
	if date == "" || num == "" {
		return ""
	}
	return fmt.Sprintf("I-%s-%s", date, num)
}

// NormalizeTaskKey handles both T-E##-F##-### and E##-F##-### formats,
// returning the canonical T-prefixed form without any slug.
// For non-task keys or invalid input, returns the input uppercased.
//
// Examples:
//
//	T-E07-F01-001          -> T-E07-F01-001
//	E07-F01-001            -> T-E07-F01-001
//	e07-f01-001            -> T-E07-F01-001
//	E07-F01-001-task-name  -> T-E07-F01-001
//	T-E07-F01-001-slug     -> T-E07-F01-001
func (ks *KeyService) NormalizeTaskKey(key string) string {
	parsed := ks.Parse(key)
	if parsed.EntityType == EntityTypeTask {
		return parsed.Normalized
	}
	// Fallback: return uppercased input
	return strings.ToUpper(key)
}

// toLowerSlug converts a slug to lowercase, or returns empty string for empty input.
func toLowerSlug(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToLower(s)
}
