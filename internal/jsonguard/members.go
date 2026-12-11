// Package jsonguard rejects JSON that encoding/json would read ambiguously:
// it keeps the last of two members that decode into one field, and matches
// struct fields without regard to case. The package imports only the standard
// library, so packages that must not depend on each other can share it.
package jsonguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// MaxDepth bounds the recursive member walk. It equals the nesting limit of
// encoding/json's own decoder, so no document that decodes is refused for depth.
const MaxDepth = 10000

// ErrTooDeep reports nesting beyond MaxDepth.
var ErrTooDeep = errors.New("JSON nesting exceeds the depth limit")

// DuplicateMemberError reports a member that repeats another in its object.
type DuplicateMemberError struct{ Key string }

func (e *DuplicateMemberError) Error() string {
	return fmt.Sprintf("duplicate JSON member %q", e.Key)
}

// Unmarshal is json.Unmarshal for evidence: it refuses ambiguous members first.
func Unmarshal(data []byte, target any) error {
	var duplicate *DuplicateMemberError
	if err := CheckMembers(data); errors.As(err, &duplicate) || errors.Is(err, ErrTooDeep) {
		return err
	}
	// Malformed input is reported with json.Unmarshal's own error.
	return json.Unmarshal(data, target)
}

// CheckMembers walks the first JSON value in data and rejects, at any depth,
// two members of one object whose names are equal under case folding.
// Malformed input returns the decoder's error.
func CheckMembers(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	// Numbers stay text, so an out-of-range literal cannot end the walk early.
	dec.UseNumber()
	return walkValue(dec, 0)
}

func walkValue(dec *json.Decoder, depth int) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if depth == MaxDepth {
		return ErrTooDeep
	}
	switch delim {
	case '{':
		return walkObject(dec, depth+1)
	case '[':
		return walkArray(dec, depth+1)
	}
	return fmt.Errorf("unexpected JSON delimiter %q", delim)
}

func walkArray(dec *json.Decoder, depth int) error {
	for dec.More() {
		if err := walkValue(dec, depth); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func walkObject(dec *json.Decoder, depth int) error {
	seen := make(map[string]bool)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return fmt.Errorf("invalid JSON object member")
		}
		folded := foldKey(key)
		if seen[folded] {
			return &DuplicateMemberError{Key: key}
		}
		seen[folded] = true
		if err := walkValue(dec, depth); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

// encoding/json matches struct fields case-insensitively using Unicode simple folding.
func foldKey(key string) string {
	return strings.Map(func(r rune) rune {
		min := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < min {
				min = next
			}
		}
		return min
	}, key)
}
