package runner

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"unicode"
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
	ReportedModel  string
	OutputTokens   *int
}

func decodeClaudeEnvelope(raw string) (string, claudeEnvelopeMeta, error) {
	invalid := &InvalidProviderEnvelopeError{}
	if !utf8.ValidString(raw) || validateUniqueJSONKeys(raw) != nil {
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
	case "type", "subtype", "is_error", "result", "usage", "modelUsage", "model":
		if _, exists := fields[key]; exists {
			return &InvalidProviderEnvelopeError{}
		}
		fields[key] = value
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
		reportedModel: extractClaudeReportedModel(fields["modelUsage"], fields["model"]),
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
// with the strictly highest outputTokens count, falling back to top-level
// model only when modelUsage has no valid entries, and returning "" on a tie
// or when absent so the caller falls back to the requested model.
func extractClaudeReportedModel(rawModelUsage, rawModel json.RawMessage) string {
	var usage map[string]claudeModelUsageEntry
	if len(rawModelUsage) > 0 && string(rawModelUsage) != "null" {
		_ = json.Unmarshal(rawModelUsage, &usage) // non-object legacy test payloads stay empty
	}
	return resolveClaudeReportedModel(usage, extractOptionalString(rawModel))
}

func extractOptionalString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func resolveClaudeReportedModel(usage map[string]claudeModelUsageEntry, topModel string) string {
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
	if bestModel != "" {
		return bestModel
	}
	return strings.TrimSpace(topModel)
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

// parseClaudeErrorEnvelope performs a read-only parse of a Claude error
// envelope for ClassifyClaude. It rejects duplicate JSON keys at every nesting
// level so trailing fields cannot mask positive work or alter attribution.
func parseClaudeErrorEnvelope(raw string) (claudeErrorEnvelope, bool) {
	body, ok := parseClaudeResultEnvelopeBody(raw)
	if !ok {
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
		ReportedModel:  resolveClaudeReportedModel(body.ModelUsage, extractOptionalString(body.Model)),
		OutputTokens:   claudeErrorOutputTokens(body.Usage, body.ModelUsage),
	}, true
}

// extractClaudeFailureReportedModel recovers an unambiguous provider-reported
// model from a Claude JSON result envelope even when the process exited
// non-zero or returned is_error: true. Malformed or duplicate-key payloads
// fail closed with "".
func extractClaudeFailureReportedModel(raw string) string {
	body, ok := parseClaudeResultEnvelopeBody(raw)
	if !ok {
		return ""
	}
	return resolveClaudeReportedModel(body.ModelUsage, extractOptionalString(body.Model))
}

type claudeResultEnvelopeBody struct {
	Type           string                           `json:"type"`
	Subtype        string                           `json:"subtype"`
	IsError        bool                             `json:"is_error"`
	Result         string                           `json:"result"`
	Model          json.RawMessage                  `json:"model"`
	APIError       string                           `json:"api_error"`
	APIErrorType   string                           `json:"api_error_type"`
	APIErrorStatus *int                             `json:"api_error_status"`
	Usage          *claudeUsageBlock                `json:"usage"`
	ModelUsage     map[string]claudeModelUsageEntry `json:"modelUsage"`
}

func parseClaudeResultEnvelopeBody(raw string) (claudeResultEnvelopeBody, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") || !utf8.ValidString(trimmed) {
		return claudeResultEnvelopeBody{}, false
	}
	if validateUniqueJSONKeys(trimmed) != nil {
		return claudeResultEnvelopeBody{}, false
	}
	var body claudeResultEnvelopeBody
	if json.Unmarshal([]byte(trimmed), &body) != nil || body.Type != "result" {
		return claudeResultEnvelopeBody{}, false
	}
	return body, true
}

// validateUniqueJSONKeys verifies that raw contains a single valid JSON value
// with no duplicate object keys (exact or Unicode simple-folded, matching
// encoding/json field resolution) at any nesting level and no trailing tokens.
func validateUniqueJSONKeys(raw string) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	if err := validateUniqueJSONValue(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing json token")
	}
	return nil
}

func validateUniqueJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if delim == '{' {
		return validateUniqueJSONObject(dec)
	}
	if delim == '[' {
		return validateUniqueJSONArray(dec)
	}
	return errors.New("unexpected json delimiter")
}

func validateUniqueJSONObject(dec *json.Decoder) error {
	seen := make(map[string]struct{})
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := tok.(string)
		if !ok {
			return errors.New("non-string json key")
		}
		norm := canonicalFoldKey(key)
		if _, dup := seen[norm]; dup {
			return errors.New("duplicate json key")
		}
		seen[norm] = struct{}{}
		if err := validateUniqueJSONValue(dec); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('}') {
		return errors.New("unterminated json object")
	}
	return nil
}

// canonicalFoldKey maps each rune to the minimum rune in its unicode.SimpleFold
// equivalence cycle so keys that encoding/json matches to the same struct field
// (such as ASCII 's' and long s U+017F) collide in duplicate-key checks.
func canonicalFoldKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(canonicalFoldRune(r))
	}
	return b.String()
}

func canonicalFoldRune(r rune) rune {
	minRune := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < minRune {
			minRune = f
		}
	}
	return minRune
}

func validateUniqueJSONArray(dec *json.Decoder) error {
	for dec.More() {
		if err := validateUniqueJSONValue(dec); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil || tok != json.Delim(']') {
		return errors.New("unterminated json array")
	}
	return nil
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
		if entry.OutputTokens == nil || *entry.OutputTokens <= 0 {
			continue
		}
		if *entry.OutputTokens > math.MaxInt-total {
			return math.MaxInt
		}
		total += *entry.OutputTokens
	}
	return total
}
