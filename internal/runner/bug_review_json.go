package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/jsonguard"
)

// decodeReviewJSON is the decode for reviewer- or parent-supplied review
// evidence. It rejects duplicate and case-variant members, which encoding/json
// would silently collapse, and keeps accepting unknown members.
func decodeReviewJSON(data []byte, target any) error {
	return jsonguard.Unmarshal(data, target)
}

// decodeStrict additionally rejects unknown members and trailing data.
func decodeStrict(data []byte, target any) error {
	if err := jsonguard.CheckMembers(data); err != nil {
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

func checkReviewPacketMembers(packets ...[]byte) error {
	for _, packet := range packets {
		if err := jsonguard.CheckMembers(packet); err != nil {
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
