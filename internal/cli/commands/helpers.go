package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// NormalizeKey converts a key to canonical uppercase format.
func NormalizeKey(key string) string { return keys.Normalize(key) }

// IsEpicKey validates if a string is a valid epic key format (E##).
func IsEpicKey(s string) bool { return keys.IsEpicKey(s) }

// IsFeatureKey validates if a string is a valid feature key format (E##-F##).
func IsFeatureKey(s string) bool { return keys.IsFeatureKey(s) }

// IsFeatureKeySuffix validates if a string is a valid feature key suffix (F##).
func IsFeatureKeySuffix(s string) bool { return keys.IsFeatureKeySuffix(s) }

// IsBugKey validates if a string is a valid bug key format (B###).
func IsBugKey(s string) bool { return keys.IsBugKey(s) }

// IsChangeKey validates accepted change-card key aliases.
func IsChangeKey(s string) bool { return keys.IsChangeKey(s) }

// IsChangeCardKey validates accepted change-card key aliases.
func IsChangeCardKey(s string) bool { return keys.IsChangeCardKey(s) }

// IsTechDebtKey validates if a string is a valid tech-debt key format (TD-###).
func IsTechDebtKey(s string) bool { return keys.IsTechDebtKey(s) }

// IsIdeaKey validates if a string is a valid idea key format (I-YYYY-MM-DD-##).
func IsIdeaKey(s string) bool { return keys.IsIdeaKey(s) }

// IsSprintKey validates if a string is a valid sprint key format (S###).
func IsSprintKey(s string) bool { return keys.IsSprintKey(s) }

// ParseFeatureKey parses a combined feature key format (E##-F##) into epic and feature parts.
func ParseFeatureKey(s string) (epic, feature string, err error) {
	epic, feature, err = keys.ParseFeatureKey(s)
	if err != nil {
		return "", "", InvalidFeatureKeyError(s)
	}
	return epic, feature, nil
}

// resolveFeatureSuffix resolves a feature argument to a feature suffix (F##).
func resolveFeatureSuffix(featureArg, rawArg string) (string, error) {
	if IsFeatureKeySuffix(featureArg) {
		return featureArg, nil
	}
	if IsFeatureKey(featureArg) {
		_, suffix, err := ParseFeatureKey(featureArg)
		if err != nil {
			return "", err
		}
		return suffix, nil
	}
	return "", InvalidFeatureKeyError(rawArg)
}

func isTaskKey(s string) bool               { return keys.IsTaskKey(s) }
func parseTaskNumber(s string) (int, error) { return keys.ParseTaskNumber(s) }
func isShortTaskKey(s string) bool          { return keys.IsShortTaskKey(s) }

// NormalizeTaskKey converts a task key to canonical format with T- prefix.
func NormalizeTaskKey(input string) (string, error) {
	result, err := keys.NormalizeTaskKey(input)
	if err != nil {
		return "", InvalidTaskKeyError(input)
	}
	return result, nil
}

// DetectEntityType detects the entity type from a key string.
// Returns "epic", "feature", "task", "bug", "change", "tech_debt", "idea", "sprint", "question", or "unknown".
// Behavior intentionally preserved unchanged for E44-F03 KeyService delegation.
func DetectEntityType(key string) string {
	if key == "" {
		return "unknown"
	}

	normalized := NormalizeKey(key)
	if keys.NewKeyService().Parse(normalized).EntityType == keys.EntityTypeQuestion {
		return "question"
	}
	if t := detectStandaloneEntityType(normalized); t != "" {
		return t
	}
	if isTaskKey(normalized) {
		return "task"
	}
	if _, err := NormalizeTaskKey(normalized); err == nil {
		return "task"
	}
	if IsFeatureKey(normalized) || IsFeatureKeySuffix(normalized) {
		return "feature"
	}
	if IsEpicKey(normalized) {
		return "epic"
	}
	return detectSluggedEntityType(normalized)
}

func detectStandaloneEntityType(normalized string) string {
	switch {
	case IsBugKey(normalized):
		return "bug"
	case IsChangeKey(normalized):
		return "change"
	case IsIdeaKey(normalized):
		return "idea"
	case IsTechDebtKey(normalized):
		return "tech_debt"
	// Check sprint key (S###) — strict 3-digit format so notes/links/etc.
	// resolve sprint keys via DetectEntityType (B030).
	case IsSprintKey(normalized):
		return "sprint"
	default:
		return ""
	}
}

func detectSluggedEntityType(normalized string) string {
	parts := strings.Split(normalized, "-")
	for _, p := range parts {
		if p == "" {
			return "unknown"
		}
	}
	if len(parts) >= 3 && IsEpicKey(parts[0]) && IsFeatureKeySuffix(parts[1]) {
		return "feature"
	}
	if len(parts) >= 2 && IsFeatureKeySuffix(parts[0]) {
		return "feature"
	}
	if len(parts) >= 2 && IsEpicKey(parts[0]) {
		return "epic"
	}
	return "unknown"
}

func normalizeEntityTypeForWorkflow(entityType string) string {
	return action.NormalizeEntityType(entityType)
}

// narrowActionServiceForEntity applies normalizeEntityTypeForWorkflow once so
// `shark next` and `shark run` share one seam for the B034 fix.
func narrowActionServiceForEntity(root action.ActionService, entityType string) action.ActionService {
	return root.ForEntity(normalizeEntityTypeForWorkflow(entityType))
}

func applySizeLabelToMap(result map[string]interface{}, sizable interface{}) {
	type sizeGetter interface {
		GetSize() *int
	}
	sg, ok := sizable.(sizeGetter)
	if !ok || sg == nil {
		return
	}
	size := sg.GetSize()
	if size == nil {
		return
	}
	if label, err := models.SizeLabel(*size); err == nil {
		result["size_label"] = label
	}
}

// ensureSizeFieldsAlwaysPresent guarantees both "size" and "size_label" keys
// exist in the JSON map (null when unset) so callers can rely on `--field size`
// / `--field size_label` and `jq has("size")` (B032).
func ensureSizeFieldsAlwaysPresent(result map[string]interface{}, sizable interface{}) {
	type sizeGetter interface {
		GetSize() *int
	}
	sg, ok := sizable.(sizeGetter)
	if !ok || sg == nil {
		return
	}
	size := sg.GetSize()
	if size == nil {
		result["size"] = nil
		result["size_label"] = nil
		return
	}
	result["size"] = *size
	if label, err := models.SizeLabel(*size); err == nil {
		result["size_label"] = label
	} else {
		result["size_label"] = nil
	}
}

func promoteEntityScalarFields(infoMap map[string]interface{}, entity models.Entity) {
	if infoMap == nil || entity == nil {
		return
	}
	if v := reflect.ValueOf(entity); v.Kind() == reflect.Pointer && v.IsNil() {
		return
	}
	infoMap["key"] = entity.GetKey()
	infoMap["title"] = entity.GetTitle()
	infoMap["status"] = entity.GetStatus()
	infoMap["description"] = entity.GetDescription()
}

func buildEnrichedJSON(entity interface{}, orchestratorAction *config.PopulatedAction, validTransitions []string) (map[string]interface{}, error) {
	entityJSON, err := json.Marshal(entity)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal entity: %w", err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(entityJSON, &result); err != nil {
		return nil, fmt.Errorf("failed to unmarshal entity JSON to map: %w", err)
	}
	applySizeLabelToMap(result, entity)
	result["valid_transitions"] = validTransitions
	result["orchestrator_action"] = orchestratorAction
	return result, nil
}

func getAgentIdentifier(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if user := os.Getenv("USER"); user != "" {
		return user
	}
	return ""
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func validateAllowedLocalFlags(cmd *cobra.Command, allowed map[string]struct{}, verb string) error {
	var unsupported string
	cmd.Flags().Visit(func(flag *pflag.Flag) {
		if unsupported != "" || cmd.LocalFlags().Lookup(flag.Name) == nil {
			return
		}
		if _, ok := allowed[flag.Name]; !ok {
			unsupported = flag.Name
		}
	})
	if unsupported != "" {
		return fmt.Errorf("unsupported Question %s flag --%s", verb, unsupported)
	}
	return nil
}

func formatSize(s *int) string {
	if s == nil {
		return "—"
	}
	label, err := models.SizeLabel(*s)
	if err != nil {
		return fmt.Sprintf("%d", *s)
	}
	return fmt.Sprintf("%s (%d)", label, *s)
}
