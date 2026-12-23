// Package envelopeguards centralizes shared payload bounds, bounded-text
// validation, forbidden-content detection, and duplicate JSON key scanning
// reused across Question state, GateResult v1, and worker-control envelopes.
package envelopeguards

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Shared byte and collection bounds for bounded envelope payloads.
const (
	SummaryMaxBytes    = 1000
	PointerMaxBytes    = 2048
	IdentityMaxBytes   = 256
	MaxCollectionItems = 100
	MaxPayloadBytes    = 256 * 1024
)

var credentialLabelPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)password\s*=`),
	regexp.MustCompile(`(?i)authorization\s*:`),
	regexp.MustCompile(`(?i)bearer(?:\s|:)`),
}

var forbiddenSubstrings = []string{"api_key", "system prompt", "user prompt", "assistant:"}

// CredentialLabelPatterns returns a defensive copy of the compiled regular
// expressions that identify credential label markers in bounded text.
func CredentialLabelPatterns() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(credentialLabelPatterns))
	copy(out, credentialLabelPatterns)
	return out
}

// ForbiddenSubstrings returns a defensive copy of the lowercase substrings
// disallowed in bounded text.
func ForbiddenSubstrings() []string {
	out := make([]string, len(forbiddenSubstrings))
	copy(out, forbiddenSubstrings)
	return out
}

// ContainsForbiddenContent reports whether value contains any disallowed
// credential label pattern or forbidden substring.
func ContainsForbiddenContent(value string) bool {
	for _, pattern := range credentialLabelPatterns {
		if pattern.MatchString(value) {
			return true
		}
	}
	lower := strings.ToLower(value)
	for _, marker := range forbiddenSubstrings {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// BoundedTextViolation classifies the first bounded-text rule violated by a
// candidate string.
type BoundedTextViolation int

const (
	// BoundedTextOK indicates value passed every bounded-text check.
	BoundedTextOK BoundedTextViolation = iota
	// BoundedTextNotTrimmed indicates leading or trailing whitespace.
	BoundedTextNotTrimmed
	// BoundedTextInvalidUTF8 indicates value is not valid UTF-8.
	BoundedTextInvalidUTF8
	// BoundedTextOutOfBounds indicates byte length is outside [minBytes, maxBytes].
	BoundedTextOutOfBounds
	// BoundedTextForbidden indicates value matched a forbidden content marker.
	BoundedTextForbidden
)

// CheckBoundedText checks value against the shared bounded-text contract in
// strict precedence order: trimmed, valid UTF-8, byte length bounds, and
// forbidden content markers.
func CheckBoundedText(value string, minBytes, maxBytes int) BoundedTextViolation {
	if strings.TrimSpace(value) != value {
		return BoundedTextNotTrimmed
	}
	if !utf8.ValidString(value) {
		return BoundedTextInvalidUTF8
	}
	if n := len(value); n < minBytes || n > maxBytes {
		return BoundedTextOutOfBounds
	}
	if ContainsForbiddenContent(value) {
		return BoundedTextForbidden
	}
	return BoundedTextOK
}

// FindDuplicateJSONKey walks data as a JSON token stream and returns the first
// key repeated within the same JSON object at any nesting depth. Malformed JSON
// token errors are ignored so callers report syntax failures from their typed
// decoder.
func FindDuplicateJSONKey(data []byte) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return "", false
	}
	return findDuplicateInValue(dec, tok)
}

func findDuplicateInValue(dec *json.Decoder, tok json.Token) (string, bool) {
	delim, ok := tok.(json.Delim)
	if !ok {
		return "", false
	}
	switch delim {
	case '{':
		return findDuplicateInObject(dec)
	case '[':
		return findDuplicateInArray(dec)
	default:
		return "", false
	}
}

func findDuplicateInObject(dec *json.Decoder) (string, bool) {
	seen := make(map[string]struct{})
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return "", false
		}
		key, ok := keyTok.(string)
		if !ok {
			return "", false
		}
		if _, exists := seen[key]; exists {
			return key, true
		}
		seen[key] = struct{}{}

		valTok, err := dec.Token()
		if err != nil {
			return "", false
		}
		if dupKey, dup := findDuplicateInValue(dec, valTok); dup {
			return dupKey, true
		}
	}
	if _, err := dec.Token(); err != nil { // consume closing '}'
		return "", false
	}
	return "", false
}

func findDuplicateInArray(dec *json.Decoder) (string, bool) {
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		if dupKey, dup := findDuplicateInValue(dec, tok); dup {
			return dupKey, true
		}
	}
	if _, err := dec.Token(); err != nil { // consume closing ']'
		return "", false
	}
	return "", false
}
