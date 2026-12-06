package runner

import (
	"fmt"
	"strings"
	"time"
)

// renderPlainLine renders one event in D3's plain-text format:
//
//	<ts>  <event>  <entity_key>  key=value key=value ...
//
// Fixed leading columns use two spaces. key=value pairs are single-space
// separated, and empty values are omitted from the plain-text representation.
func renderPlainLine(line ndjsonLine) string {
	var sb strings.Builder
	sb.WriteString(line.TS)
	sb.WriteString("  ")
	sb.WriteString(line.Event)
	sb.WriteString("  ")
	sb.WriteString(line.EntityKey)

	tokens := make([]string, 0, 9)
	tokens = appendPlainToken(tokens, "status", line.Status)
	tokens = appendPlainToken(tokens, "action", line.Action)
	tokens = appendPlainToken(tokens, "agent", line.AgentType)
	tokens = appendPlainToken(tokens, "provider", line.Provider)
	if line.Simulated {
		tokens = appendPlainToken(tokens, "simulated", "true")
	}
	if line.WouldDispatch {
		tokens = appendPlainToken(tokens, "would_dispatch", "true")
	}
	tokens = appendPlainToken(tokens, "route_availability", line.RouteAvailability)
	tokens = appendPlainToken(tokens, "stage", formatElapsed(time.Duration(line.StageElapsedMs)*time.Millisecond))
	tokens = appendPlainToken(tokens, "total", formatElapsed(time.Duration(line.TotalElapsedMs)*time.Millisecond))

	if len(tokens) > 0 {
		sb.WriteString("  ")
		sb.WriteString(strings.Join(tokens, " "))
	}
	return sb.String()
}

func appendPlainToken(tokens []string, key, value string) []string {
	if value == "" {
		return tokens
	}
	return append(tokens, key+"="+value)
}

// formatElapsed renders a duration truncated to whole seconds in D3's units.
// Never empty, so stage=/total= are present in all plain-text event records.
func formatElapsed(d time.Duration) string {
	total := int64(d / time.Second)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh%02dm%02ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm%02ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}
