package models

import (
	"strings"
	"testing"
	"time"
)

func TestValidateQuestionBoundedText(t *testing.T) {
	tests := []struct {
		name, field, value string
		minBytes, maxBytes int
		wantMsg            string
	}{
		{"valid", "responses.summary", "ok summary", 1, questionResponseMaxBytes, ""},
		{"untrimmed", "responses.summary", " leading", 1, questionResponseMaxBytes, "responses.summary must be trimmed; use a typed note or authoritative record pointer"},
		{"invalid utf8", "responses.summary", "bad\xffvalue", 1, questionResponseMaxBytes, "responses.summary must be valid UTF-8; use a typed note or authoritative record pointer"},
		{"empty", "resolution_owner", "", 1, questionIdentityMaxBytes, "resolution_owner must contain 1 through 256 UTF-8 bytes; use a typed note or authoritative record pointer"},
		{"too long", "responses.summary", strings.Repeat("x", questionResponseMaxBytes+1), 1, questionResponseMaxBytes, "responses.summary must contain 1 through 1000 UTF-8 bytes; use a typed note or authoritative record pointer"},
		{"credential pattern", "responses.summary", "Bearer tok", 1, questionResponseMaxBytes, "responses.summary contains forbidden credential, rendered prompt, or transcript material; use a typed note or authoritative record pointer"},
		{"forbidden substring", "responses.summary", "system prompt leaked", 1, questionResponseMaxBytes, "responses.summary contains forbidden credential, rendered prompt, or transcript material; use a typed note or authoritative record pointer"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateQuestionBoundedText(tt.field, tt.value, tt.minBytes, tt.maxBytes)
			if tt.wantMsg == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tt.wantMsg {
				t.Fatalf("error = %v, want %q", err, tt.wantMsg)
			}
		})
	}
}

func TestQuestionStateValidate_ResponseResponderChecks(t *testing.T) {
	now := time.Now().UTC()
	baseResp := func(responder string) QuestionResponse {
		return QuestionResponse{
			SessionID:       "sess-1",
			Responder:       responder,
			Summary:         "ok summary",
			EvidencePointer: "docs/evidence.md",
			RecordedAt:      now,
		}
	}

	t.Run("duplicate response responder rejected", func(t *testing.T) {
		state := QuestionState{
			ResolutionOwner: "owner",
			Responders: []QuestionResponder{
				{Identity: "alice", Status: QuestionResponderCompleted},
			},
			Responses: []QuestionResponse{baseResp("alice"), baseResp("alice")},
		}
		err := state.Validate()
		want := "responses contains duplicate responder; use a typed note or authoritative record pointer"
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %q", err, want)
		}
	})

	t.Run("unknown response responder rejected", func(t *testing.T) {
		state := QuestionState{
			ResolutionOwner: "owner",
			Responders: []QuestionResponder{
				{Identity: "alice", Status: QuestionResponderPending},
			},
			Responses: []QuestionResponse{baseResp("bob")},
		}
		err := state.Validate()
		want := "responses has unknown responder; use a typed note or authoritative record pointer"
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %q", err, want)
		}
	})
}
