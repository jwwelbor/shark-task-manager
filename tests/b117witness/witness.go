// Package b117witness records and checks runtime witnesses for the B117
// coverage inventory. A test calls Record only after the assertion that
// observes a fixed expected value passed; the checker then rejects any
// inventory ID that no passing test witnessed.
package b117witness

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
)

// EnvFile names the file witnesses are appended to. Unset disables recording.
const EnvFile = "B117_WITNESS_FILE"

var mu sync.Mutex

// Line is one witness record.
type Line struct {
	ID   string `json:"id"`
	Test string `json:"test"`
}

// Record appends a witness for id when the calling test has not failed so far.
// Call it directly after the assertion it vouches for.
func Record(t testing.TB, id string) {
	t.Helper()
	path := os.Getenv(EnvFile)
	if path == "" || t.Failed() {
		return
	}
	data, err := json.Marshal(Line{ID: id, Test: t.Name()})
	if err != nil {
		t.Fatalf("b117 witness: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("b117 witness file: %v", err)
	}
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		t.Fatalf("b117 witness write: %v", err)
	}
}

// Entry is one inventory row mapped to a plan clause.
type Entry struct {
	ID             string `json:"id"`
	Clause         string `json:"clause"`
	Kind           string `json:"kind"` // "behavioral" needs a witness; "evidence" does not
	Test           string `json:"test,omitempty"`
	Boundary       string `json:"boundary"`
	Observation    string `json:"observation"`
	Counterfactual string `json:"counterfactual,omitempty"`
}

// Check reconciles the inventory against witness lines and reports every
// missing, duplicate inventory ID, unknown, misattributed or stale-identity problem.
// Repeated witness IDs from valid subtests are permitted.
func Check(inventory []Entry, witnessIdentity, expectedIdentity string, lines []Line) error {
	var problems []string
	if witnessIdentity == "" || witnessIdentity != expectedIdentity {
		problems = append(problems, fmt.Sprintf("stale witnesses: recorded for %q, candidate is %q", witnessIdentity, expectedIdentity))
	}
	known, inventoryProblems := indexInventory(inventory)
	seen, lineProblems := matchLines(known, lines)
	problems = append(problems, inventoryProblems...)
	problems = append(problems, lineProblems...)
	for _, entry := range inventory {
		if entry.Kind == "behavioral" && !seen[entry.ID] {
			problems = append(problems, "missing witness "+entry.ID)
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("%d witness problem(s):\n  %s", len(problems), strings.Join(problems, "\n  "))
}

func indexInventory(inventory []Entry) (map[string]Entry, []string) {
	var problems []string
	known := map[string]Entry{}
	for _, entry := range inventory {
		if _, dup := known[entry.ID]; dup {
			problems = append(problems, "duplicate inventory ID "+entry.ID)
		}
		if entry.Kind == "behavioral" && entry.Test == "" {
			problems = append(problems, "behavioral entry without test: "+entry.ID)
		}
		known[entry.ID] = entry
	}
	return known, problems
}

func matchLines(known map[string]Entry, lines []Line) (map[string]bool, []string) {
	var problems []string
	seen := map[string]bool{}
	for _, line := range lines {
		entry, ok := known[line.ID]
		switch {
		case !ok:
			problems = append(problems, "unknown witness ID "+line.ID)
		case entry.Kind != "behavioral":
			problems = append(problems, "witness for non-behavioral ID "+line.ID)
		case line.Test != entry.Test && !strings.HasPrefix(line.Test, entry.Test+"/"):
			problems = append(problems, fmt.Sprintf("witness %s came from %s, inventory maps it to %s", line.ID, line.Test, entry.Test))
		default:
			seen[line.ID] = true
		}
	}
	return seen, problems
}
