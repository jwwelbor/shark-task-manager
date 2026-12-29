package templates

import (
	"fmt"
	"strings"
	"text/template"

	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
)

// stripFrontmatter removes a leading YAML frontmatter block from prompt content
// if present. The frontmatter must be delimited by `---` on its own line at the
// very top of the file and a closing `---` on its own line. The returned content
// is the body without the frontmatter; if no frontmatter is present, content is
// returned unchanged.
//
// This is applied to .md prompt files in Shark 2.0; .tmpl files are returned
// unchanged so legacy templates render exactly as before.
func stripFrontmatter(content string) string {
	// Frontmatter must start with --- on the first line.
	if !strings.HasPrefix(content, "---\n") && !strings.HasPrefix(content, "---\r\n") {
		return content
	}

	// Find the closing --- on its own line.
	rest := content[strings.Index(content, "\n")+1:]
	lines := splitLines(rest)
	for i, line := range lines {
		if line == "---" {
			return strings.Join(lines[i+1:], "\n")
		}
	}

	// No closing delimiter — treat as if there were no frontmatter.
	return content
}

// splitLines splits s into lines, preserving line ordering and trimming the
// trailing newline of each line. Handles both LF and CRLF endings.
func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n")
}

// orchestratorFuncs returns custom template functions for orchestrator templates.
//
// The function set is deliberately small: comparison + string predicates +
// complexity-tier shortcuts + harness predicates + Sprig-style data-structure
// helpers (`dict`, `list`, `default`) used by Shark 2.0 partials.
func orchestratorFuncs() template.FuncMap {
	return template.FuncMap{
		"eq": func(a, b interface{}) bool { return a == b },
		"ne": func(a, b interface{}) bool { return a != b },
		"isEmpty": func(s string) bool {
			return strings.TrimSpace(s) == ""
		},
		"isSimple":   func(tier string) bool { return tier == "SIMPLE" },
		"isStandard": func(tier string) bool { return tier == "STANDARD" },
		"isComplex":  func(tier string) bool { return tier == "COMPLEX" },
		// Harness predicate helpers (E34-F01, spec.md §3.2/REQ-F-004) and
		// model-class / agy launcher helpers (E07-F46 REQ-F-011, E07-F47 seam).
		"isHarness":  func(want, got string) bool { return strings.EqualFold(want, got) },
		"isClaude":   func(got string) bool { return strings.EqualFold(got, "claude") },
		"isCodex":    func(got string) bool { return strings.EqualFold(got, "codex") },
		"isAgy":      func(got string) bool { return strings.EqualFold(got, "agy") },
		"isDeep":     func(got string) bool { return strings.EqualFold(got, modelclass.Deep) },
		"isBalanced": func(got string) bool { return strings.EqualFold(got, modelclass.Balanced) },
		"isFast":     func(got string) bool { return strings.EqualFold(got, modelclass.Fast) },
		"dict":       templateDict,
		"list":       func(items ...interface{}) []interface{} { return items },
		"default":    templateDefault,
	}
}

func templateDict(pairs ...interface{}) (map[string]interface{}, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("dict requires an even number of arguments, got %d", len(pairs))
	}
	out := make(map[string]interface{}, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		key, ok := pairs[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict key at position %d must be a string, got %T", i, pairs[i])
		}
		out[key] = pairs[i+1]
	}
	return out, nil
}

func templateDefault(fallback interface{}, value interface{}) interface{} {
	if value == nil {
		return fallback
	}
	if s, ok := value.(string); ok && s == "" {
		return fallback
	}
	return value
}
