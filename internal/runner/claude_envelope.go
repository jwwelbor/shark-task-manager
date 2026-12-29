package runner

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// InvalidProviderEnvelopeError indicates an unusable provider transport result.
type InvalidProviderEnvelopeError struct {
	Provider string
}

// Error returns a bounded diagnostic for an invalid provider envelope.
func (e *InvalidProviderEnvelopeError) Error() string {
	if e != nil && e.Provider != "" {
		return "invalid " + e.Provider + " provider envelope"
	}
	return "invalid Claude provider envelope"
}

type claudeEnvelopeMeta struct {
	reportedModel string
	outputTokens  *int
}

type claudeUsageBlock struct {
	OutputTokens *int `json:"output_tokens"`
}

type claudeModelUsageEntry struct {
	OutputTokens *int `json:"outputTokens"`
}

type claudeErrorEnvelope struct {
	Subtype        string
	IsError        bool
	Result         string
	APIError       string
	APIErrorType   string
	APIErrorStatus *int
	OutputTokens   *int
}

func decodeClaudeEnvelope(raw string) (string, claudeEnvelopeMeta, error) {
	invalid := &InvalidProviderEnvelopeError{}
	if !utf8.ValidString(raw) {
		return "", claudeEnvelopeMeta{}, invalid
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return "", claudeEnvelopeMeta{}, invalid
	}
	fields := map[string]json.RawMessage{}
	if readClaudeFields(dec, fields) != nil {
		return "", claudeEnvelopeMeta{}, invalid
	}

	if tok, err = dec.Token(); err != nil || tok != json.Delim('}') {
		return "", claudeEnvelopeMeta{}, invalid
	}
	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		return "", claudeEnvelopeMeta{}, invalid
	}
	reply, err := validateClaudeFields(fields)
	if err != nil {
		return "", claudeEnvelopeMeta{}, err
	}
	return reply, extractClaudeMeta(fields), nil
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
		if err := storeClaudeField(fields, key, value); err != nil {
			return err
		}
	}
	return nil
}

func storeClaudeField(fields map[string]json.RawMessage, key string, value json.RawMessage) error {
	switch key {
	case "type", "subtype", "is_error", "result":
		if _, exists := fields[key]; exists {
			return &InvalidProviderEnvelopeError{}
		}
		fields[key] = value
	case "usage", "modelUsage":
		if _, exists := fields[key]; !exists {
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

func extractClaudeMeta(fields map[string]json.RawMessage) claudeEnvelopeMeta {
	return claudeEnvelopeMeta{
		reportedModel: extractClaudeReportedModel(fields["modelUsage"]),
		outputTokens:  extractClaudeOutputTokens(fields["usage"]),
	}
}

func extractClaudeOutputTokens(raw json.RawMessage) *int {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var u claudeUsageBlock
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	return nonNegIntPtr(u.OutputTokens)
}

// extractClaudeReportedModel implements TD-07: selects the modelUsage entry
// with the strictly highest outputTokens count, returning "" on a tie or when
// absent so the caller falls back to the requested model.
func extractClaudeReportedModel(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var usage map[string]claudeModelUsageEntry
	if json.Unmarshal(raw, &usage) != nil {
		return ""
	}
	bestModel, bestTokens, tied := "", -1, false
	for model, entry := range usage {
		name, tokens, ok := validModelUsageTokens(model, entry)
		if !ok {
			continue
		}
		if tokens > bestTokens {
			bestModel, bestTokens, tied = name, tokens, false
		} else if tokens == bestTokens {
			tied = true
		}
	}
	if tied {
		return ""
	}
	return bestModel
}

func validModelUsageTokens(model string, entry claudeModelUsageEntry) (string, int, bool) {
	name := strings.TrimSpace(model)
	if name == "" || entry.OutputTokens == nil || *entry.OutputTokens < 0 {
		return "", 0, false
	}
	return name, *entry.OutputTokens, true
}

func nonNegIntPtr(p *int) *int {
	if p == nil || *p < 0 {
		return nil
	}
	v := *p
	return &v
}

// parseClaudeErrorEnvelope performs a lenient, read-only parse of a Claude
// error envelope for ClassifyClaude. It never relaxes decodeClaudeEnvelope.
func parseClaudeErrorEnvelope(raw string) (claudeErrorEnvelope, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") || !utf8.ValidString(trimmed) {
		return claudeErrorEnvelope{}, false
	}
	var body struct {
		Type           string                           `json:"type"`
		Subtype        string                           `json:"subtype"`
		IsError        bool                             `json:"is_error"`
		Result         string                           `json:"result"`
		APIError       string                           `json:"api_error"`
		APIErrorType   string                           `json:"api_error_type"`
		APIErrorStatus *int                             `json:"api_error_status"`
		Usage          *claudeUsageBlock                `json:"usage"`
		ModelUsage     map[string]claudeModelUsageEntry `json:"modelUsage"`
	}
	if json.Unmarshal([]byte(trimmed), &body) != nil || body.Type != "result" {
		return claudeErrorEnvelope{}, false
	}
	if !body.IsError && !strings.HasPrefix(body.Subtype, "error") {
		return claudeErrorEnvelope{}, false
	}
	return claudeErrorEnvelope{
		Subtype:        body.Subtype,
		IsError:        body.IsError,
		Result:         body.Result,
		APIError:       body.APIError,
		APIErrorType:   body.APIErrorType,
		APIErrorStatus: body.APIErrorStatus,
		OutputTokens:   claudeErrorOutputTokens(body.Usage, body.ModelUsage),
	}, true
}

func claudeErrorOutputTokens(usage *claudeUsageBlock, modelUsage map[string]claudeModelUsageEntry) *int {
	var outTokens *int
	if usage != nil {
		outTokens = nonNegIntPtr(usage.OutputTokens)
	}
	if modelOut := sumClaudeModelOutputTokens(modelUsage); modelOut > 0 {
		if outTokens == nil || *outTokens < modelOut {
			return &modelOut
		}
	}
	return outTokens
}

func sumClaudeModelOutputTokens(usage map[string]claudeModelUsageEntry) int {
	total := 0
	for _, entry := range usage {
		if entry.OutputTokens != nil && *entry.OutputTokens > 0 {
			total += *entry.OutputTokens
		}
	}
	return total
}
