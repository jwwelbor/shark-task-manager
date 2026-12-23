package commands

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
)

// ParseFeatureListArgs parses positional arguments for feature list command.
func ParseFeatureListArgs(args []string) (*string, error) {
	if len(args) == 0 {
		return nil, nil
	}
	if len(args) > 1 {
		return nil, TooManyArgumentsError(1, len(args))
	}
	epicKey := NormalizeKey(args[0])
	if !IsEpicKey(epicKey) {
		return nil, InvalidEpicKeyError(args[0])
	}
	return &epicKey, nil
}

// ParseTaskListArgs parses positional arguments for task list command.
func ParseTaskListArgs(args []string) (*string, *string, error) {
	if len(args) == 0 {
		return nil, nil, nil
	}
	if len(args) > 2 {
		return nil, nil, TooManyArgumentsError(2, len(args))
	}
	if len(args) == 1 {
		return parseSingleTaskListArg(args[0])
	}
	epicNormalized := NormalizeKey(args[0])
	if !IsEpicKey(epicNormalized) {
		return nil, nil, InvalidEpicKeyError(args[0])
	}
	featureSuffix, err := resolveFeatureSuffix(NormalizeKey(args[1]), args[1])
	if err != nil {
		return nil, nil, err
	}
	return &epicNormalized, &featureSuffix, nil
}

func parseSingleTaskListArg(raw string) (*string, *string, error) {
	normalized := NormalizeKey(raw)
	if IsFeatureKey(normalized) {
		epic, feature, err := ParseFeatureKey(normalized)
		if err != nil {
			return nil, nil, err
		}
		return &epic, &feature, nil
	}
	if IsEpicKey(normalized) {
		return &normalized, nil, nil
	}
	if len(normalized) > 0 && normalized[0] == 'E' {
		return nil, nil, InvalidEpicKeyError(raw)
	}
	if strings.Contains(normalized, "-") || (len(normalized) > 0 && normalized[0] == 'F') {
		return nil, nil, InvalidFeatureKeyError(raw)
	}
	return nil, nil, InvalidPositionalArgsError("task list",
		fmt.Sprintf("invalid key format %q - expected E## or E##-F##", raw),
		[]string{"shark task list E07", "shark task list E07-F01", "shark task list e07"})
}

// ParseListArgs parses positional arguments for the list command dispatcher.
func ParseListArgs(args []string) (command string, epicKey, featureKey *string, err error) {
	if len(args) == 0 {
		return "epic", nil, nil, nil
	}
	if len(args) > 2 {
		return "", nil, nil, TooManyArgumentsError(2, len(args))
	}
	if len(args) == 1 {
		return parseSingleListArg(args[0])
	}
	epicNormalized := NormalizeKey(args[0])
	if !IsEpicKey(epicNormalized) {
		return "", nil, nil, InvalidEpicKeyError(args[0])
	}
	featureSuffix, err := resolveFeatureSuffix(NormalizeKey(args[1]), args[1])
	if err != nil {
		return "", nil, nil, err
	}
	return "task", &epicNormalized, &featureSuffix, nil
}

func listKeywordCommand(normalized string) string {
	switch normalized {
	case "IDEA", "IDEAS":
		return "idea"
	case "QUESTION", "QUESTIONS":
		return "question"
	case "BUG", "BUGS":
		return "bug"
	case "CHANGE", "CHANGES", "CHANGE-CARD", "CHANGE-CARDS", "CHANGE_CARD", "CHANGE_CARDS":
		return "change"
	case "TECH-DEBT", "TECH_DEBT", "TECHDEBT", "TD":
		return "tech_debt"
	case "SPRINT", "SPRINTS":
		return "sprint"
	default:
		return ""
	}
}

func parseSingleListArg(raw string) (string, *string, *string, error) {
	normalized := NormalizeKey(raw)
	if kw := listKeywordCommand(normalized); kw != "" {
		return kw, nil, nil, nil
	}
	if IsSprintKey(normalized) {
		return "sprint", &normalized, nil, nil
	}
	if IsFeatureKey(normalized) {
		epic, feature, err := ParseFeatureKey(normalized)
		if err != nil {
			return "", nil, nil, err
		}
		return "task", &epic, &feature, nil
	}
	if IsEpicKey(normalized) {
		return "feature", &normalized, nil, nil
	}
	return "", nil, nil, invalidSingleListArgError(raw, normalized)
}

func invalidSingleListArgError(raw, normalized string) error {
	if len(normalized) > 0 && normalized[0] == 'E' {
		return InvalidEpicKeyError(raw)
	}
	if strings.Contains(normalized, "-") || (len(normalized) > 0 && normalized[0] == 'F') {
		return InvalidFeatureKeyError(raw)
	}
	return InvalidPositionalArgsError("list",
		fmt.Sprintf("invalid key format %q - expected E##, E##-F##, bugs, changes, tech-debt, or ideas", raw),
		[]string{"shark list E07", "shark list E07-F01", "shark list bugs", "shark list changes", "shark list tech-debt"})
}

// ParseGetArgs parses positional arguments for the get command dispatcher.
func ParseGetArgs(args []string) (command string, key string, err error) {
	interpreter := newScopeInterpreter()
	parsedScope, err := interpreter.ParseScope(args)
	if err != nil {
		if len(args) == 0 {
			return "", "", MissingArgumentsError(1, 0, []string{
				"shark get E07", "shark get E07-F01", "shark get T-E07-F01-001",
			})
		}
		return "", "", err
	}
	return string(parsedScope.Type), parsedScope.Key, nil
}

func newScopeInterpreter() scopeInterpreter { return &scopeInterpreterImpl{} }

type scopeInterpreter interface {
	ParseScope(args []string) (*parsedScope, error)
}

type parsedScope struct {
	Type scopeType
	Key  string
}

type scopeType string

const (
	scopeEpic       scopeType = "epic"
	scopeFeature    scopeType = "feature"
	scopeTask       scopeType = "task"
	scopeBug        scopeType = "bug"
	scopeChange     scopeType = "change"
	scopeChangeCard scopeType = "change_card"
	scopeTechDebt   scopeType = "tech_debt"
	scopeIdea       scopeType = "idea"
	scopeSprint     scopeType = "sprint"
	scopeQuestion   scopeType = "question"
)

type scopeInterpreterImpl struct{}

func (s *scopeInterpreterImpl) ParseScope(args []string) (*parsedScope, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("no arguments provided")
	}
	if len(args) > 3 {
		return nil, TooManyArgumentsError(3, len(args))
	}
	if len(args) == 1 {
		return parseSingleGetScope(args[0])
	}
	epicNormalized := NormalizeKey(args[0])
	if !IsEpicKey(epicNormalized) {
		return nil, InvalidEpicKeyError(args[0])
	}
	featureSuffix, err := resolveFeatureSuffix(NormalizeKey(args[1]), args[1])
	if err != nil {
		return nil, err
	}
	if len(args) == 2 {
		return &parsedScope{Type: scopeFeature, Key: epicNormalized + "-" + featureSuffix}, nil
	}
	taskNum, err := parseTaskNumber(args[2])
	if err != nil {
		return nil, err
	}
	return &parsedScope{Type: scopeTask, Key: fmt.Sprintf("T-%s-%s-%03d", epicNormalized, featureSuffix, taskNum)}, nil
}

func parseSingleGetScope(raw string) (*parsedScope, error) {
	normalized := NormalizeKey(raw)
	if ps, err := matchKnownSingleScope(normalized); ps != nil || err != nil {
		return ps, err
	}
	return nil, singleScopeFormatError(raw, normalized)
}

func matchKnownSingleScope(normalized string) (*parsedScope, error) {
	if ps, err := matchWorkItemScope(normalized); ps != nil || err != nil {
		return ps, err
	}
	return matchHierarchyScope(normalized), nil
}

func matchWorkItemScope(normalized string) (*parsedScope, error) {
	if keys.NewKeyService().Parse(normalized).EntityType == keys.EntityTypeQuestion {
		return &parsedScope{Type: scopeQuestion, Key: normalized}, nil
	}
	if IsBugKey(normalized) {
		return &parsedScope{Type: scopeBug, Key: normalized}, nil
	}
	if IsChangeKey(normalized) {
		canonical, err := keys.NormalizeChangeKey(normalized)
		if err != nil {
			return nil, err
		}
		return &parsedScope{Type: scopeChange, Key: canonical}, nil
	}
	if IsIdeaKey(normalized) {
		return &parsedScope{Type: scopeIdea, Key: normalized}, nil
	}
	if IsTechDebtKey(normalized) {
		return &parsedScope{Type: scopeTechDebt, Key: normalized}, nil
	}
	return nil, nil
}

func matchHierarchyScope(normalized string) *parsedScope {
	if isTaskKey(normalized) {
		return &parsedScope{Type: scopeTask, Key: normalized}
	}
	if normalizedTaskKey, err := NormalizeTaskKey(normalized); err == nil {
		return &parsedScope{Type: scopeTask, Key: normalizedTaskKey}
	}
	if IsFeatureKey(normalized) {
		return &parsedScope{Type: scopeFeature, Key: normalized}
	}
	if IsEpicKey(normalized) {
		return &parsedScope{Type: scopeEpic, Key: normalized}
	}
	if IsSprintKey(normalized) {
		return &parsedScope{Type: scopeSprint, Key: normalized}
	}
	return nil
}

func singleScopeFormatError(raw, normalized string) error {
	if err := hierarchyScopeFormatError(raw, normalized); err != nil {
		return err
	}
	if err := workItemScopeFormatError(raw, normalized); err != nil {
		return err
	}
	return InvalidPositionalArgsError("get",
		fmt.Sprintf("invalid key format %q - expected E## (epic), E##-F## (feature), E##-F##-### (task), B### (bug), CC-### (change card, C###/CC### aliases accepted), TD-### (tech debt), or S### (sprint)", raw),
		[]string{"shark get E07", "shark get E07-F01", "shark get T-E07-F01-001", "shark get B001", "shark get CC-001", "shark get TD-001", "shark get S001"})
}

func hierarchyScopeFormatError(raw, normalized string) error {
	if len(normalized) == 0 {
		return nil
	}
	if normalized[0] == 'T' && !strings.HasPrefix(normalized, "TD") {
		return InvalidTaskKeyError(raw)
	}
	if normalized[0] == 'E' && !strings.Contains(normalized, "-") {
		return InvalidEpicKeyError(raw)
	}
	if strings.Contains(normalized, "-") && !strings.HasPrefix(normalized, "TD") || normalized[0] == 'F' {
		return InvalidFeatureKeyError(raw)
	}
	return nil
}

func workItemScopeFormatError(raw, normalized string) error {
	if strings.HasPrefix(normalized, "TD") {
		return InvalidPositionalArgsError("get",
			fmt.Sprintf("invalid tech-debt key format %q - expected TD-### (e.g., TD-001)", raw),
			[]string{"shark get TD-001", "shark get TD-042", "shark td get TD-001"})
	}
	if len(normalized) > 0 && normalized[0] == 'B' {
		return InvalidPositionalArgsError("get",
			fmt.Sprintf("invalid bug key format %q - expected B### (e.g., B001)", raw),
			[]string{"shark get B001", "shark get B042", "shark bug get B001"})
	}
	if len(normalized) > 0 && normalized[0] == 'C' {
		return InvalidPositionalArgsError("get",
			fmt.Sprintf("invalid change card key format %q - expected CC-### (also accepts C### or CC### aliases)", raw),
			[]string{"shark get CC-001", "shark get C001", "shark change get CC001"})
	}
	return nil
}

// ParseFeatureCreateArgs parses positional arguments for feature create command.
func ParseFeatureCreateArgs(args []string) (*string, *string, error) {
	if len(args) < 2 {
		return nil, nil, MissingArgumentsError(2, len(args), []string{
			"shark feature create E07 \"Feature Title\"",
			"shark feature create E04 \"User Management\"",
		})
	}
	if len(args) > 2 {
		return nil, nil, TooManyArgumentsError(2, len(args))
	}
	epicKey := NormalizeKey(args[0])
	if !IsEpicKey(epicKey) {
		return nil, nil, InvalidEpicKeyError(args[0])
	}
	title := args[1]
	return &epicKey, &title, nil
}

// ParseTaskCreateArgs parses positional arguments for task create command.
func ParseTaskCreateArgs(args []string) (*string, *string, *string, error) {
	if len(args) < 2 {
		return nil, nil, nil, MissingArgumentsError(2, len(args), []string{
			"shark task create E07 F01 \"Task Title\"",
			"shark task create E07-F01 \"Task Title\"",
		})
	}
	if len(args) > 3 {
		return nil, nil, nil, TooManyArgumentsError(3, len(args))
	}
	if len(args) == 3 {
		epicKey := NormalizeKey(args[0])
		if !IsEpicKey(epicKey) {
			return nil, nil, nil, InvalidEpicKeyError(args[0])
		}
		featureKey, err := resolveFeatureSuffix(NormalizeKey(args[1]), args[1])
		if err != nil {
			return nil, nil, nil, err
		}
		title := args[2]
		return &epicKey, &featureKey, &title, nil
	}
	combinedKey := NormalizeKey(args[0])
	if !IsFeatureKey(combinedKey) {
		return nil, nil, nil, InvalidFeatureKeyError(args[0])
	}
	epicKey, featureKey, err := ParseFeatureKey(combinedKey)
	if err != nil {
		return nil, nil, nil, err
	}
	title := args[1]
	return &epicKey, &featureKey, &title, nil
}
