package routing

import (
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
)

// MaxClassRoutes is the inclusive maximum length of a class route list (REQ-F-006).
const MaxClassRoutes = 8

// Config holds the validated `.sharkconfig.json` "routing" block.
type Config struct {
	Classes map[string][]Route
	Steps   map[string]Target
}

// ParseConfig parses and validates a raw JSON-decoded "routing" value.
func ParseConfig(raw interface{}) (*Config, error) {
	obj, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("routing must be a JSON object")
	}
	if err := rejectUnknownRoutingMembers(obj); err != nil {
		return nil, err
	}

	cfg := &Config{}
	if classesRaw, exists := obj["classes"]; exists {
		classes, err := parseClassesMap(classesRaw)
		if err != nil {
			return nil, err
		}
		cfg.Classes = classes
	}
	if stepsRaw, exists := obj["steps"]; exists {
		steps, err := parseStepsMap(stepsRaw)
		if err != nil {
			return nil, err
		}
		cfg.Steps = steps
	}
	return cfg, nil
}

func rejectUnknownRoutingMembers(obj map[string]interface{}) error {
	for _, key := range sortedMapKeys(obj) {
		if key != "classes" && key != "steps" {
			return fmt.Errorf("routing.%s: unknown routing field", key)
		}
	}
	return nil
}

func parseClassesMap(raw interface{}) (map[string][]Route, error) {
	obj, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("routing.classes must be a JSON object")
	}
	out := make(map[string][]Route, len(obj))
	for _, className := range sortedMapKeys(obj) {
		if !modelclass.IsValid(className) {
			return nil, fmt.Errorf("routing.classes.%s: unknown model class", className)
		}
		routes, err := parseClassRouteList(className, obj[className])
		if err != nil {
			return nil, err
		}
		out[className] = routes
	}
	return out, nil
}

func parseClassRouteList(className string, raw interface{}) ([]Route, error) {
	items, ok := raw.([]interface{})
	if !ok {
		return nil, fmt.Errorf("routing.classes.%s must be an array of routes", className)
	}
	if len(items) == 0 || len(items) > MaxClassRoutes {
		return nil, fmt.Errorf("routing.classes.%s must contain 1..%d routes (got %d)", className, MaxClassRoutes, len(items))
	}
	routes := make([]Route, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("routing.classes.%s[%d] must be a string", className, i)
		}
		r, err := ParseRoute(s)
		if err != nil {
			return nil, fmt.Errorf("routing.classes.%s[%d]: %w", className, i, err)
		}
		key := r.String()
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("routing.classes.%s[%d]: duplicate route %q", className, i, key)
		}
		seen[key] = struct{}{}
		routes = append(routes, r)
	}
	return routes, nil
}

func parseStepsMap(raw interface{}) (map[string]Target, error) {
	obj, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("routing.steps must be a JSON object")
	}
	out := make(map[string]Target, len(obj))
	for _, stepKey := range sortedMapKeys(obj) {
		normKey, err := NormalizeStepKey(stepKey)
		if err != nil {
			return nil, fmt.Errorf("routing.steps.%s: %w", stepKey, err)
		}
		if _, dup := out[normKey]; dup {
			return nil, fmt.Errorf("routing.steps.%s: duplicates normalized step key %q", stepKey, normKey)
		}
		s, ok := obj[stepKey].(string)
		if !ok {
			return nil, fmt.Errorf("routing.steps.%s must be a string", stepKey)
		}
		target, err := ParseTarget(s)
		if err != nil {
			return nil, fmt.Errorf("routing.steps.%s: %w", stepKey, err)
		}
		out[normKey] = target
	}
	return out, nil
}

// ValidateConfig validates an in-memory *Config against REQ-F-006 rules.
func ValidateConfig(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	if err := validateConfigClasses(cfg.Classes); err != nil {
		return err
	}
	return validateConfigSteps(cfg.Steps)
}

func validateConfigClasses(classes map[string][]Route) error {
	keys := make([]string, 0, len(classes))
	for k := range classes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, className := range keys {
		if !modelclass.IsValid(className) {
			return fmt.Errorf("routing.classes.%s: unknown model class", className)
		}
		if err := validateRouteSlice(className, classes[className]); err != nil {
			return err
		}
	}
	return nil
}

func validateRouteSlice(className string, routes []Route) error {
	if len(routes) == 0 || len(routes) > MaxClassRoutes {
		return fmt.Errorf("routing.classes.%s must contain 1..%d routes (got %d)", className, MaxClassRoutes, len(routes))
	}
	seen := make(map[string]struct{}, len(routes))
	for i, r := range routes {
		parsed, err := ParseRoute(r.String())
		if err != nil {
			return fmt.Errorf("routing.classes.%s[%d]: %w", className, i, err)
		}
		key := parsed.String()
		if _, dup := seen[key]; dup {
			return fmt.Errorf("routing.classes.%s[%d]: duplicate route %q", className, i, key)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateConfigSteps(steps map[string]Target) error {
	keys := make([]string, 0, len(steps))
	for k := range steps {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, stepKey := range keys {
		if _, err := NormalizeStepKey(stepKey); err != nil {
			return fmt.Errorf("routing.steps.%s: %w", stepKey, err)
		}
		if _, err := ParseTarget(steps[stepKey].String()); err != nil {
			return fmt.Errorf("routing.steps.%s: %w", stepKey, err)
		}
	}
	return nil
}

func sortedMapKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
