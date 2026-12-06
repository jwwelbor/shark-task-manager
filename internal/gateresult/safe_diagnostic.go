package gateresult

import (
	"regexp"
	"strings"
)

var diagnosticMarkers = regexp.MustCompile(`(?i)api_key|system prompt|user prompt|assistant:`)

// SafeDiagnostic removes text markers prohibited in persisted gate summaries.
func SafeDiagnostic(value string) string {
	value = diagnosticMarkers.ReplaceAllString(value, "[redacted]")
	for _, pattern := range credentialLabelPatterns {
		value = pattern.ReplaceAllString(value, "[redacted]")
	}
	return strings.TrimSpace(value)
}
