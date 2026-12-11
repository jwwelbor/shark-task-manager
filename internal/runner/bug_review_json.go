package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
)

// rejectReviewDuplicateMembers checks the original sidecar before typed decoding
// can collapse ambiguous object members, including nested findings.
func rejectReviewDuplicateMembers(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil {
		return err
	}
	return walkReviewJSON(dec, token)
}

func walkReviewJSON(dec *json.Decoder, token json.Token) error {
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		return walkReviewJSONObject(dec)
	case '[':
		for dec.More() {
			item, err := dec.Token()
			if err != nil {
				return err
			}
			if err := walkReviewJSON(dec, item); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	}
	return fmt.Errorf("unexpected JSON delimiter %q", delim)
}

func walkReviewJSONObject(dec *json.Decoder) error {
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
		folded := foldReviewJSONKey(key)
		if seen[folded] {
			return fmt.Errorf("duplicate review JSON member %q", key)
		}
		seen[folded] = true
		value, err := dec.Token()
		if err != nil {
			return err
		}
		if err := walkReviewJSON(dec, value); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

// decodeReviewJSON is the decode for reviewer- or parent-supplied review
// evidence. It rejects duplicate and case-variant members, which encoding/json
// would silently collapse, and keeps accepting unknown members.
func decodeReviewJSON(data []byte, target any) error {
	if err := rejectReviewDuplicateMembers(data); err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

// decodeStrict additionally rejects unknown members and trailing data.
func decodeStrict(data []byte, target any) error {
	if err := rejectReviewDuplicateMembers(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}

// encoding/json matches struct fields case-insensitively using Unicode simple folding.
func foldReviewJSONKey(key string) string {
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

func checkReviewPacketMembers(packets ...[]byte) error {
	for _, packet := range packets {
		if err := rejectReviewDuplicateMembers(packet); err != nil {
			return err
		}
	}
	return nil
}

func readUnambiguousReviewPackets(req gatepersist.Request) ([]byte, []byte, error) {
	_, angles, err := readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return nil, nil, err
	}
	_, decisions, err := readBugEvidence(req, "bug_review_decisions")
	if err != nil {
		return nil, nil, err
	}
	if err := checkReviewPacketMembers(angles, decisions); err != nil {
		return nil, nil, err
	}
	return angles, decisions, nil
}
