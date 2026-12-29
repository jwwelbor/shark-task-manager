package runner

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

type agyUsageBlock struct {
	OutputTokens   *int `json:"output_tokens"`
	ThinkingTokens *int `json:"thinking_tokens"`
}

type agyErrorEnvelope struct {
	Status         string
	Response       string
	ErrorMsg       string
	NumTurns       *int
	OutputTokens   *int
	ThinkingTokens *int
}

// decodeAgyEnvelope strictly decodes a single JSON object emitted by
// `agy -p ... --output-format json`. It rejects invalid UTF-8, duplicate keys,
// trailing data, non-SUCCESS status, error fields, interrupted/timeout turns,
// and empty responses so prose or partial framing is never accepted.
func decodeAgyEnvelope(raw string) (string, *int, error) {
	invalid := &InvalidProviderEnvelopeError{Provider: "agy"}
	if !utf8.ValidString(raw) || validateUniqueJSONKeys(raw) != nil {
		return "", nil, invalid
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "", nil, invalid
	}
	fields := map[string]json.RawMessage{}
	if readAgyFields(dec, fields) != nil {
		return "", nil, invalid
	}
	if tok, err = dec.Token(); err != nil || tok != json.Delim('}') {
		return "", nil, invalid
	}
	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		return "", nil, invalid
	}
	return validateAgyFields(fields)
}

func readAgyFields(dec *json.Decoder, fields map[string]json.RawMessage) error {
	invalid := &InvalidProviderEnvelopeError{Provider: "agy"}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return invalid
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		if _, exists := fields[key]; exists {
			return invalid
		}
		fields[key] = value
	}
	return nil
}

func validateAgyFields(fields map[string]json.RawMessage) (string, *int, error) {
	invalid := &InvalidProviderEnvelopeError{Provider: "agy"}
	status, response, ok := decodeAgyCoreFields(fields)
	if !ok || status != "SUCCESS" || strings.TrimSpace(response) == "" {
		return "", nil, invalid
	}
	if !validateAgyOptionalSuccessFields(fields) {
		return "", nil, invalid
	}
	return response, extractAgyOutputTokens(fields["usage"]), nil
}

func decodeAgyCoreFields(fields map[string]json.RawMessage) (string, string, bool) {
	for _, key := range []string{"status", "response"} {
		if len(fields[key]) == 0 || string(fields[key]) == "null" {
			return "", "", false
		}
	}
	var status, response string
	if json.Unmarshal(fields["status"], &status) != nil || json.Unmarshal(fields["response"], &response) != nil {
		return "", "", false
	}
	return status, response, true
}

func validateAgyOptionalSuccessFields(fields map[string]json.RawMessage) bool {
	if raw := fields["error"]; len(raw) > 0 && string(raw) != "null" {
		var errMsg string
		if json.Unmarshal(raw, &errMsg) != nil || strings.TrimSpace(errMsg) != "" {
			return false
		}
	}
	if raw := fields["finished_reason"]; len(raw) > 0 && string(raw) != "null" {
		var reason string
		if json.Unmarshal(raw, &reason) != nil {
			return false
		}
		if reason != "" && reason != "stop" {
			return false
		}
	}
	return true
}

func extractAgyOutputTokens(raw json.RawMessage) *int {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var u agyUsageBlock
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	return nonNegIntPtr(u.OutputTokens)
}

// parseAgyErrorEnvelope performs a lenient, read-only parse of an agy error
// JSON object for failure classification. It is never used on the success path.
func parseAgyErrorEnvelope(raw string) (agyErrorEnvelope, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") || !utf8.ValidString(trimmed) {
		return agyErrorEnvelope{}, false
	}
	if validateUniqueJSONKeys(trimmed) != nil {
		return agyErrorEnvelope{}, false
	}
	var body struct {
		Status   string         `json:"status"`
		Response string         `json:"response"`
		Error    string         `json:"error"`
		NumTurns *int           `json:"num_turns"`
		Usage    *agyUsageBlock `json:"usage"`
	}
	if err := json.Unmarshal([]byte(trimmed), &body); err != nil {
		return agyErrorEnvelope{}, false
	}
	if !strings.EqualFold(body.Status, "ERROR") && strings.TrimSpace(body.Error) == "" {
		return agyErrorEnvelope{}, false
	}
	var outTokens, thinkingTokens *int
	if body.Usage != nil {
		outTokens = nonNegIntPtr(body.Usage.OutputTokens)
		thinkingTokens = nonNegIntPtr(body.Usage.ThinkingTokens)
	}
	return agyErrorEnvelope{
		Status:         body.Status,
		Response:       body.Response,
		ErrorMsg:       body.Error,
		NumTurns:       body.NumTurns,
		OutputTokens:   outTokens,
		ThinkingTokens: thinkingTokens,
	}, true
}
