package gatepersist

import (
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
)

// B098: the rework prompts must name the note type and metadata key this
// package writes, so renaming either constant fails here instead of silently
// leaving the prompts pointing at notes that no longer exist.
func TestB098_ReworkPromptsNameWrittenFindingNotes(t *testing.T) {
	prompts := []string{
		"change/development.md", "bug/development.md", "task/development.md",
		"tech_debt/triaged.md", "tech_debt/in_progress.md",
	}
	for _, name := range prompts {
		body, err := sharkdata.ReadEmbedded("prompts/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var line string
		for _, l := range strings.Split(string(body), "\n") {
			if strings.HasPrefix(l, "REOPENED OR REWORK DISPATCH:") {
				line = l
			}
		}
		for _, want := range []string{noteTypeReviewFinding, metaDisposition} {
			if !strings.Contains(line, want) {
				t.Errorf("%s: reopen line does not name %q", name, want)
			}
		}
	}
}
