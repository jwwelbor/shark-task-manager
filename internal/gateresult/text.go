package gateresult

import (
	"strconv"

	"github.com/jwwelbor/shark-task-manager/internal/envelopeguards"
)

// boundedText enforces the shared bounded-text contract for every GateResult
// free-text field: trimmed, valid UTF-8, within [minBytes, maxBytes], and
// free of forbidden credential/rendered-prompt/transcript markers.
func boundedText(field, value string, minBytes, maxBytes int) error {
	switch envelopeguards.CheckBoundedText(value, minBytes, maxBytes) {
	case envelopeguards.BoundedTextNotTrimmed:
		return newValidationError(field, ErrorClassBounds, "must be trimmed")
	case envelopeguards.BoundedTextInvalidUTF8:
		return newValidationError(field, ErrorClassBounds, "must be valid UTF-8")
	case envelopeguards.BoundedTextOutOfBounds:
		return newValidationError(field, ErrorClassBounds, "must contain "+strconv.Itoa(minBytes)+" through "+strconv.Itoa(maxBytes)+" UTF-8 bytes")
	case envelopeguards.BoundedTextForbidden:
		return newValidationError(field, ErrorClassForbiddenContent, "must not contain credential, rendered prompt, or transcript material")
	default:
		return nil
	}
}
