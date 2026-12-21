package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func validateQuestionReadQuery(query url.Values, allowed map[string]struct{}) error {
	for name, values := range query {
		if _, ok := allowed[name]; !ok {
			return fmt.Errorf("unsupported Question query parameter %q", name)
		}
		if len(values) != 1 {
			return fmt.Errorf("Question query parameter %q must appear exactly once", name)
		}
	}
	return nil
}

func requiredQuestionReadText(query url.Values, field string) (string, error) {
	values, ok := query[field]
	if !ok || len(values) != 1 || values[0] == "" || strings.TrimSpace(values[0]) != values[0] {
		return "", fmt.Errorf("%s is required and must be trimmed", field)
	}
	return values[0], nil
}

func requiredQuestionReadIdentity(query url.Values, field string) (string, error) {
	identity, err := requiredQuestionReadText(query, field)
	if err != nil {
		return "", err
	}
	if err := services.ValidateQuestionReadIdentity(field, identity); err != nil {
		return "", err
	}
	return identity, nil
}

func questionReadPage(query url.Values) (int, int, error) {
	limit, offset := 50, 0
	for _, input := range []struct {
		name        string
		destination *int
	}{{"limit", &limit}, {"offset", &offset}} {
		if _, present := query[input.name]; !present {
			continue
		}
		value := query.Get(input.name)
		parsed, err := strconv.Atoi(value)
		if value == "" || err != nil {
			return 0, 0, fmt.Errorf("%s must be an integer", input.name)
		}
		*input.destination = parsed
	}
	if limit < 1 || limit > 100 {
		return 0, 0, fmt.Errorf("limit must be between 1 and 100")
	}
	if offset < 0 {
		return 0, 0, fmt.Errorf("offset must be zero or greater")
	}
	return limit, offset, nil
}

func focusedQuestionTarget(rawKey string) (models.EntityType, string, error) {
	return keys.ClassifyQuestionLinkTarget(rawKey)
}

type questionRequest struct {
	Title       *string `json:"title,omitempty"`
	Summary     *string `json:"summary,omitempty"`
	Requester   *string `json:"requester,omitempty"`
	Description *string `json:"description,omitempty"`
	Blocking    *bool   `json:"blocking,omitempty"`
}

// questionUpdateRequest deliberately has a separate transport shape from
// creation. Status remains present only so PATCH can report it as an explicit
// forbidden field; all other undeclared members are rejected by the strict
// decoder below before the service can read or write a Question.
type questionUpdateRequest struct {
	Title       *string `json:"title,omitempty"`
	Summary     *string `json:"summary,omitempty"`
	Requester   *string `json:"requester,omitempty"`
	Description *string `json:"description,omitempty"`
	Blocking    *bool   `json:"blocking,omitempty"`
	Status      *string `json:"status,omitempty"`
}

type configureQuestionWorkflowRequest struct {
	ResolutionOwner *string  `json:"resolution_owner"`
	Responders      []string `json:"responders"`
}
type questionResponseRequest struct {
	Session         *string `json:"session"`
	Responder       *string `json:"responder"`
	Summary         *string `json:"summary"`
	EvidencePointer *string `json:"evidence_pointer"`
}
type resolveQuestionRequest struct {
	Owner             *string `json:"owner"`
	ResolutionKind    *string `json:"resolution_kind"`
	ResolutionPointer *string `json:"resolution_pointer"`
}
type closeQuestionRequest struct {
	Owner        *string `json:"owner"`
	Reason       *string `json:"reason"`
	SupersededBy *string `json:"superseded_by,omitempty"`
}

func decodeQuestionOperation(w http.ResponseWriter, r *http.Request, request any) bool {
	return decodeStrictJSONBody(w, r, request, "invalid request body")
}

func decodeStrictJSONBody(w http.ResponseWriter, r *http.Request, dst any, badRequestMsg string) bool {
	r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		respondDecodeError(w, err, badRequestMsg)
		return false
	}
	if err := rejectTrailingJSON(decoder); err != nil {
		respondDecodeError(w, err, badRequestMsg)
		return false
	}
	return true
}

func requiredQuestionRequestField(w http.ResponseWriter, field string, value *string) (string, bool) {
	if value == nil || *value == "" {
		respondError(w, http.StatusBadRequest, field+" is required")
		return "", false
	}
	return *value, true
}

func validateQuestionListQuery(query url.Values) error {
	for name := range query {
		if _, ok := questionListQueryKeys[name]; !ok {
			return fmt.Errorf("unsupported Question list query parameter %q", name)
		}
	}
	return nil
}

// rejectTrailingJSON makes PATCH a single-document contract. Decoding only
// the first value would otherwise accept a valid update followed by arbitrary
// JSON, weakening the boundary before service invocation.
func rejectTrailingJSON(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values")
		}
		return err
	}
	return nil
}

func valueOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func boolOrFalse(v *bool) bool { return v != nil && *v }
