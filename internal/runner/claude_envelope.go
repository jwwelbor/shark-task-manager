package runner

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// InvalidProviderEnvelopeError indicates an unusable Claude transport result.
type InvalidProviderEnvelopeError struct{}

// Error returns a bounded diagnostic for an invalid Claude provider envelope.
func (*InvalidProviderEnvelopeError) Error() string { return "invalid Claude provider envelope" }

func decodeClaudeEnvelope(raw string) (string, error) {
	invalid := &InvalidProviderEnvelopeError{}
	if !utf8.ValidString(raw) {
		return "", invalid
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "", invalid
	}
	fields := map[string]json.RawMessage{}
	if readClaudeFields(dec, fields) != nil {
		return "", invalid
	}

	if tok, err = dec.Token(); err != nil || tok != json.Delim('}') {
		return "", invalid
	}
	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		return "", invalid
	}
	return validateClaudeFields(fields)
}

func readClaudeFields(dec *json.Decoder, fields map[string]json.RawMessage) error {
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return &InvalidProviderEnvelopeError{}
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		switch key {
		case "type", "subtype", "is_error", "result":
			if _, exists := fields[key]; exists {
				return &InvalidProviderEnvelopeError{}
			}
			fields[key] = value
		}
	}
	return nil
}

func validateClaudeFields(fields map[string]json.RawMessage) (string, error) {
	invalid := &InvalidProviderEnvelopeError{}
	var typ, subtype, reply string
	var isError bool
	for _, key := range []string{"type", "subtype", "is_error", "result"} {
		if len(fields[key]) == 0 || string(fields[key]) == "null" {
			return "", invalid
		}
	}
	if !decodeClaudeValues(fields, &typ, &subtype, &isError, &reply) {
		return "", invalid
	}
	if typ != "result" || subtype != "success" || isError || strings.TrimSpace(reply) == "" {
		return "", invalid
	}

	return reply, nil
}

func decodeClaudeValues(fields map[string]json.RawMessage, typ, subtype *string, isError *bool, reply *string) bool {
	return json.Unmarshal(fields["type"], typ) == nil && json.Unmarshal(fields["subtype"], subtype) == nil &&
		json.Unmarshal(fields["is_error"], isError) == nil && json.Unmarshal(fields["result"], reply) == nil
}
