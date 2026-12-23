package envelopeguards

import (
	"regexp"
	"strings"
	"testing"
)

func TestCheckBoundedText(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		minBytes int
		maxBytes int
		want     BoundedTextViolation
	}{
		{name: "valid value", value: "summary text", minBytes: 1, maxBytes: 50, want: BoundedTextOK},
		{name: "leading space", value: " summary", minBytes: 1, maxBytes: 50, want: BoundedTextNotTrimmed},
		{name: "trailing newline", value: "summary\n", minBytes: 1, maxBytes: 50, want: BoundedTextNotTrimmed},
		{name: "invalid utf8", value: "bad\xfftext", minBytes: 1, maxBytes: 50, want: BoundedTextInvalidUTF8},
		{name: "too short", value: "", minBytes: 1, maxBytes: 50, want: BoundedTextOutOfBounds},
		{name: "too long", value: strings.Repeat("a", 6), minBytes: 1, maxBytes: 5, want: BoundedTextOutOfBounds},
		{name: "boundary min exact", value: "a", minBytes: 1, maxBytes: 5, want: BoundedTextOK},
		{name: "boundary max exact", value: "abcde", minBytes: 1, maxBytes: 5, want: BoundedTextOK},
		{name: "forbidden credential", value: "password=secret", minBytes: 1, maxBytes: 50, want: BoundedTextForbidden},
		{name: "forbidden substring", value: "read api_key here", minBytes: 1, maxBytes: 50, want: BoundedTextForbidden},
		{
			name:     "precedence not trimmed beats invalid utf8 out of bounds and forbidden",
			value:    " \xff password=secret ",
			minBytes: 1,
			maxBytes: 2,
			want:     BoundedTextNotTrimmed,
		},
		{
			name:     "precedence invalid utf8 beats out of bounds and forbidden",
			value:    "\xffpassword=secret",
			minBytes: 1,
			maxBytes: 2,
			want:     BoundedTextInvalidUTF8,
		},
		{
			name:     "precedence out of bounds beats forbidden",
			value:    "password=x",
			minBytes: 1,
			maxBytes: 5,
			want:     BoundedTextOutOfBounds,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CheckBoundedText(tt.value, tt.minBytes, tt.maxBytes); got != tt.want {
				t.Fatalf("CheckBoundedText(%q, %d, %d) = %v, want %v", tt.value, tt.minBytes, tt.maxBytes, got, tt.want)
			}
		})
	}
}

func TestFindDuplicateJSONKey(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		wantKey string
		wantDup bool
	}{
		{name: "valid flat object", data: `{"a":1,"b":2}`, wantKey: "", wantDup: false},
		{name: "same key in sibling objects", data: `{"items":[{"k":1},{"k":2}]}`, wantKey: "", wantDup: false},
		{name: "top level duplicate", data: `{"a":1,"a":2}`, wantKey: "a", wantDup: true},
		{name: "nested object duplicate", data: `{"outer":{"x":1,"y":{"z":1,"z":2}}}`, wantKey: "z", wantDup: true},
		{name: "duplicate inside array object", data: `{"arr":[{"ok":true},{"id":1,"id":2}]}`, wantKey: "id", wantDup: true},
		{name: "escaped key matches unescaped key", data: `{"a":1,"\u0061":2}`, wantKey: "a", wantDup: true},
		{name: "non object root valid", data: `[{"a":1,"b":2},42,"x"]`, wantKey: "", wantDup: false},
		{name: "primitive root valid", data: `"hello"`, wantKey: "", wantDup: false},
		{name: "malformed json ignored", data: `{"a":`, wantKey: "", wantDup: false},
		{name: "empty input ignored", data: ``, wantKey: "", wantDup: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotKey, gotDup := FindDuplicateJSONKey([]byte(tt.data))
			if gotDup != tt.wantDup || gotKey != tt.wantKey {
				t.Fatalf("FindDuplicateJSONKey(%s) = (%q, %v), want (%q, %v)", tt.data, gotKey, gotDup, tt.wantKey, tt.wantDup)
			}
		})
	}
}

func TestPatternsAndSubstrings(t *testing.T) {
	patterns := CredentialLabelPatterns()
	if len(patterns) != 3 {
		t.Fatalf("len(CredentialLabelPatterns()) = %d, want 3", len(patterns))
	}
	patterns[0] = regexp.MustCompile(`never-matches-anything`)
	if !ContainsForbiddenContent("password=abc") {
		t.Fatal("mutating returned patterns slice affected ContainsForbiddenContent")
	}

	substrings := ForbiddenSubstrings()
	if len(substrings) != 4 {
		t.Fatalf("len(ForbiddenSubstrings()) = %d, want 4", len(substrings))
	}
	substrings[0] = "replaced"
	if !ContainsForbiddenContent("api_key") {
		t.Fatal("mutating returned substrings slice affected ContainsForbiddenContent")
	}

	forbiddenSamples := []string{
		"PASSWORD=secret",
		"password = secret",
		"Authorization: token",
		"authorization : token",
		"Bearer abc123",
		"bearer:abc123",
		"my API_KEY value",
		"leaked System Prompt text",
		"leaked user prompt text",
		"Assistant: hello",
	}
	for _, sample := range forbiddenSamples {
		if !ContainsForbiddenContent(sample) {
			t.Errorf("ContainsForbiddenContent(%q) = false, want true", sample)
		}
	}

	allowedSamples := []string{
		"ordinary summary",
		"passwordless login flow",
		"authorization flow overview",
		"forbearance policy",
		"assistant role description",
	}
	for _, sample := range allowedSamples {
		if ContainsForbiddenContent(sample) {
			t.Errorf("ContainsForbiddenContent(%q) = true, want false", sample)
		}
	}
}
