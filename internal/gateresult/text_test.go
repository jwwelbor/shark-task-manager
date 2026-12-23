package gateresult

import (
	"errors"
	"strings"
	"testing"
)

func TestBoundedText(t *testing.T) {
	tests := []struct {
		name, field, value string
		minBytes, maxBytes int
		wantClass          ErrorClass
		wantMsg            string
	}{
		{"valid", "summary", "valid summary", 1, SummaryMaxBytes, "", ""},
		{"untrimmed", "summary", "summary ", 1, SummaryMaxBytes, ErrorClassBounds, "must be trimmed"},
		{"invalid utf8", "summary", "bad\xffutf8", 1, SummaryMaxBytes, ErrorClassBounds, "must be valid UTF-8"},
		{"empty", "findings[0].severity", "", 1, IdentityMaxBytes, ErrorClassBounds, "must contain 1 through 256 UTF-8 bytes"},
		{"too long", "summary", strings.Repeat("a", SummaryMaxBytes+1), 1, SummaryMaxBytes, ErrorClassBounds, "must contain 1 through 1000 UTF-8 bytes"},
		{"credential pattern", "summary", "Authorization: secret", 1, SummaryMaxBytes, ErrorClassForbiddenContent, "must not contain credential, rendered prompt, or transcript material"},
		{"forbidden substring", "summary", "assistant: hello", 1, SummaryMaxBytes, ErrorClassForbiddenContent, "must not contain credential, rendered prompt, or transcript material"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := boundedText(tt.field, tt.value, tt.minBytes, tt.maxBytes)
			if tt.wantMsg == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var vErr *ValidationError
			if !errors.As(err, &vErr) {
				t.Fatalf("expected *ValidationError, got %T: %v", err, err)
			}
			if vErr.Field != tt.field || vErr.Class != tt.wantClass || vErr.Message != tt.wantMsg {
				t.Fatalf("ValidationError = (%q, %q, %q), want (%q, %q, %q)", vErr.Field, vErr.Class, vErr.Message, tt.field, tt.wantClass, tt.wantMsg)
			}
		})
	}
}
