package gaterun

import "github.com/jwwelbor/shark-task-manager/internal/jsonguard"

// decodeRetained is the decode for every retained run record. Two spellings of
// one member would let a reader accept a record that says two things.
func decodeRetained(data []byte, target any) error {
	return jsonguard.Unmarshal(data, target)
}
