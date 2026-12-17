package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// reworkLimitKeyPresence mirrors encoding/json's case-insensitive struct field
// matching while retaining duplicate-key information that map decoding loses.
func reworkLimitKeyPresence(data []byte) (present, ambiguous bool, err error) {
	d := json.NewDecoder(bytes.NewReader(data))
	tok, err := d.Token()
	if err != nil {
		return false, false, err
	}
	if tok != json.Delim('{') {
		return false, false, fmt.Errorf("expected JSON object")
	}
	count, err := countReworkLimitKeys(d)
	if err != nil {
		return false, false, err
	}
	if _, err = d.Token(); err != nil {
		return false, false, err
	}
	if _, err = d.Token(); err != io.EOF {
		if err == nil {
			return false, false, fmt.Errorf("unexpected trailing JSON")
		}
		return false, false, err
	}
	return count > 0, count > 1, nil
}

func countReworkLimitKeys(d *json.Decoder) (int, error) {
	count := 0
	for d.More() {
		keyToken, tokenErr := d.Token()
		if tokenErr != nil {
			return 0, tokenErr
		}
		key, ok := keyToken.(string)
		if !ok {
			return 0, fmt.Errorf("expected JSON object key")
		}
		var value json.RawMessage
		if decodeErr := d.Decode(&value); decodeErr != nil {
			return 0, decodeErr
		}
		if strings.EqualFold(key, "rework_limit") {
			count++
		}
	}
	return count, nil
}

// DefaultReworkLimit is the consecutive automatic rework ceiling used when
// neither the workflow nor the step declares rework_limit (E42-F02).
const DefaultReworkLimit = 3

// ReworkLimit is a declared rework_limit. Decoding never fails: an invalid
// value is kept so that validation reports it and resolution fails closed. A
// decode error would instead discard the whole workflow file, and the loader
// would fall back to the embedded default limit.
type ReworkLimit struct {
	value   int
	invalid string
}

// UnmarshalJSON records a positive integer, or the raw text of any other value.
func (l *ReworkLimit) UnmarshalJSON(data []byte) error {
	var n int
	if err := json.Unmarshal(data, &n); err != nil || n < 1 {
		l.value, l.invalid = 0, string(bytes.TrimSpace(data))
		return nil
	}
	l.value, l.invalid = n, ""
	return nil
}

// MarshalJSON writes the declared value back unchanged.
func (l ReworkLimit) MarshalJSON() ([]byte, error) {
	if l.invalid != "" {
		return []byte(l.invalid), nil
	}
	return json.Marshal(l.value)
}

func (l *ReworkLimit) resolve(scope string) (int, error) {
	if l.invalid != "" {
		return 0, fmt.Errorf("%s rework_limit must be a positive integer, got %s", scope, l.invalid)
	}
	return l.value, nil
}

// ResolveReworkLimit returns the effective rework ceiling for results produced
// at status: the step's rework_limit, else the workflow's, else
// DefaultReworkLimit. Pre-code planning steps (is_planning: true) are capped
// at DefaultReworkLimit (3) per TD-276. An invalid declared value is an error,
// never a number.
func (w *WorkflowConfig) ResolveReworkLimit(status string) (int, error) {
	if w == nil {
		return DefaultReworkLimit, nil
	}
	st := w.stepFor(status)
	limit, err := w.resolveDeclaredReworkLimit(status, st)
	if err != nil {
		return 0, err
	}
	if st != nil && st.IsPlanning && limit > DefaultReworkLimit {
		return DefaultReworkLimit, nil
	}
	return limit, nil
}

func (w *WorkflowConfig) resolveDeclaredReworkLimit(status string, st *Step) (int, error) {
	if st != nil && (st.reworkLimitPresent || st.ReworkLimit != nil) {
		if st.ReworkLimit == nil {
			return 0, fmt.Errorf("step %q rework_limit must be a positive integer, got null", status)
		}
		return st.ReworkLimit.resolve(fmt.Sprintf("step %q", status))
	}
	if w.reworkLimitPresent || w.ReworkLimit != nil {
		if w.ReworkLimit == nil {
			return 0, fmt.Errorf("workflow rework_limit must be a positive integer, got null")
		}
		return w.ReworkLimit.resolve("workflow")
	}
	return DefaultReworkLimit, nil
}

func (w *WorkflowConfig) stepFor(status string) *Step {
	if st, ok := w.Steps[status]; ok {
		return st
	}
	return w.Steps[strings.ToLower(status)]
}

// validateReworkLimits reports the first invalid workflow or step rework_limit.
func validateReworkLimits(w *WorkflowConfig) error {
	if w.reworkLimitPresent || w.ReworkLimit != nil {
		if w.ReworkLimit == nil {
			return &WorkflowValidationError{Message: "workflow rework_limit must be a positive integer, got null", Fix: "set rework_limit to a positive integer or remove it to use the default of 3"}
		}
		if _, err := w.ReworkLimit.resolve("workflow"); err != nil {
			return &WorkflowValidationError{Message: err.Error(), Fix: "set rework_limit to a positive integer or remove it to use the default of 3"}
		}
	}
	for _, name := range sortedStepNames(w) {
		if _, err := w.ResolveReworkLimit(name); err != nil {
			return &WorkflowValidationError{Message: err.Error(), Fix: "set rework_limit to a positive integer or remove it to use the default of 3"}
		}
	}
	return nil
}
