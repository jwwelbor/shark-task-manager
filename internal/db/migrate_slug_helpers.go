package db

import "strings"

// extractEpicSlugFromPath extracts the slug from an epic file path.
// Works with epic.md paths, feature paths, and task paths.
func extractEpicSlugFromPath(filePath string) string {
	if filePath == "" {
		return ""
	}
	epicKeyStart := findEpicKeyStart(filePath)
	if epicKeyStart == -1 {
		return ""
	}
	dashIdx := strings.IndexByte(filePath[epicKeyStart:], '-')
	if dashIdx == -1 {
		return ""
	}
	slugStart := epicKeyStart + dashIdx + 1

	if epicMdIndex := strings.Index(filePath, "/epic.md"); epicMdIndex != -1 && slugStart < epicMdIndex {
		return filePath[slugStart:epicMdIndex]
	}
	if !hasFeatureOrTasksSegment(filePath) {
		return ""
	}
	slashIdx := strings.IndexByte(filePath[slugStart:], '/')
	if slashIdx == -1 {
		return ""
	}
	slug := filePath[slugStart : slugStart+slashIdx]
	// Reject feature keys extracted when the epic folder has no slug (e.g., "E08/E08-F01/...").
	if isFeatureKeyPattern(slug) {
		return ""
	}
	return slug
}

func findEpicKeyStart(filePath string) int {
	for i := 0; i < len(filePath)-2; i++ {
		if filePath[i] != 'E' {
			continue
		}
		if filePath[i+2] == '-' && isDigit(filePath[i+1]) {
			return i
		}
		if i < len(filePath)-3 && filePath[i+3] == '-' && isDigit(filePath[i+1]) && isDigit(filePath[i+2]) {
			return i
		}
	}
	return -1
}

func hasFeatureOrTasksSegment(filePath string) bool {
	if strings.Contains(filePath, "/tasks/") {
		return true
	}
	for i := 1; i < len(filePath)-6; i++ {
		if filePath[i-1] == '/' && filePath[i] == 'E' && hasFeatureKeySegment(filePath, i) {
			return true
		}
	}
	return false
}

var featureKeyPatterns = []struct {
	epicLen int
	featLen int
}{
	{1, 1},
	{2, 1},
	{1, 2},
	{2, 2},
}

func hasFeatureKeySegment(filePath string, i int) bool {
	for _, p := range featureKeyPatterns {
		if matchesFeatureDelimiters(filePath, i, p.epicLen, p.featLen) {
			return true
		}
	}
	return false
}

func matchesFeatureDelimiters(filePath string, i, epicLen, featLen int) bool {
	epicDash := i + 1 + epicLen
	featLetter := epicDash + 1
	featDash := featLetter + 1 + featLen
	if featDash >= len(filePath) {
		return false
	}
	return filePath[epicDash] == '-' && filePath[featLetter] == 'F' && filePath[featDash] == '-'
}

// isFeatureKeyPattern checks if a string matches feature key pattern (F##, F###, or F#-...).
func isFeatureKeyPattern(s string) bool {
	if len(s) < 2 || s[0] != 'F' {
		return false
	}
	if len(s) == 3 && isDigits(s[1:3]) {
		return true
	}
	if len(s) == 4 && isDigits(s[1:4]) {
		return true
	}
	return isFeaturePrefixedSlug(s)
}

func isFeaturePrefixedSlug(s string) bool {
	if len(s) <= 3 || !isDigit(s[1]) {
		return false
	}
	if s[2] == '-' {
		return true
	}
	if len(s) > 4 && isDigit(s[2]) && s[3] == '-' {
		return true
	}
	return len(s) > 5 && isDigits(s[2:4]) && s[4] == '-'
}

// extractFeatureSlugFromPath extracts the slug from a feature file path.
// Works with feature paths (prd.md, feature.md) and task paths.
func extractFeatureSlugFromPath(filePath string) string {
	if filePath == "" {
		return ""
	}
	slugStart := findFeatureSlugStart(filePath)
	if slugStart == -1 {
		return ""
	}
	for _, marker := range []string{"/prd.md", "/feature.md", "/tasks/"} {
		if idx := strings.Index(filePath, marker); idx != -1 && slugStart < idx {
			return filePath[slugStart:idx]
		}
	}
	return ""
}

func findFeatureSlugStart(filePath string) int {
	for i := 1; i < len(filePath)-6; i++ {
		if filePath[i-1] != '/' || filePath[i] != 'E' {
			continue
		}
		if start := matchFeatureKeyAt(filePath, i); start != -1 {
			return start
		}
	}
	return -1
}

func matchFeatureKeyAt(filePath string, i int) int {
	if i+6 >= len(filePath) {
		return -1
	}
	for _, p := range featureKeyPatterns {
		if start := matchFeatureDigits(filePath, i, p.epicLen, p.featLen); start != -1 {
			return start
		}
	}
	return -1
}

func matchFeatureDigits(filePath string, i, epicLen, featLen int) int {
	if !matchesFeatureDelimiters(filePath, i, epicLen, featLen) {
		return -1
	}
	epicDash := i + 1 + epicLen
	featLetter := epicDash + 1
	featDash := featLetter + 1 + featLen
	if !isDigits(filePath[i+1:epicDash]) || !isDigits(filePath[featLetter+1:featDash]) {
		return -1
	}
	return featDash + 1
}

// extractTaskSlugFromPath extracts the slug from a task file path.
// Example: "docs/plan/E04-epic/E04-F01-feature/tasks/T-E04-F01-001-some-task-description.md" -> "some-task-description".
func extractTaskSlugFromPath(filePath string) string {
	if !strings.HasSuffix(filePath, ".md") {
		return ""
	}
	filename := filePath
	if lastSlash := strings.LastIndexByte(filePath, '/'); lastSlash != -1 {
		filename = filePath[lastSlash+1:]
	}
	filename = strings.TrimSuffix(filename, ".md")

	hyphenCount := 0
	for i := 0; i < len(filename); i++ {
		if filename[i] == '-' {
			hyphenCount++
			if hyphenCount == 4 && i+1 < len(filename) {
				return filename[i+1:]
			}
		}
	}
	return ""
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return len(s) > 0
}
