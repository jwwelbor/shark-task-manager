package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
)

// CC-059: the council procedures give workers shell commands to copy. Each
// command and flag they name must exist on the real CLI, or a worker that
// follows the text verbatim is refused.
func TestCouncilProcedures_NameFlagsThatTheCLIAccepts(t *testing.T) {
	skill := filepath.Join(findRepoRootForInteractionTest(t),
		"internal", "sharkdata", "default_data", "skills", "shark-attack")

	cases := []struct {
		doc   string
		path  []string
		flags []string
	}{
		{"workflows/deliberate.md", []string{"question", "create"}, []string{"summary", "requester", "blocking"}},
		{"workflows/deliberate.md", []string{"question", "configure-workflow"}, []string{"resolution-owner", "responder"}},
		{"workflows/deliberate.md", []string{"link"}, []string{"type"}},
		{"workflows/deliberate.md", []string{"claim"}, []string{"by", "json"}},
		{"workflows/deliberate.md", []string{"question", "respond"}, []string{"session", "responder", "summary", "evidence-pointer"}},
		{"workflows/deliberate.md", []string{"question", "resolve"}, []string{"session", "resolution-owner", "resolution-kind", "resolution-pointer"}},
		{"workflows/deliberate.md", []string{"release"}, []string{"session"}},
		{"workflows/deliberate.md", []string{"notes", "add"}, []string{"type"}},
		{"workflows/deliberate.md", []string{"related-docs", "add"}, []string{"epic", "feature", "task", "bug", "change", "tech-debt"}},
		{"context/client-escalation.md", []string{"question", "supersede"}, []string{"resolution-owner", "superseded-by", "reason"}},
		{"context/client-escalation.md", []string{"question", "blocking-for"}, []string{"json"}},
		{"context/client-escalation.md", []string{"question", "open-by-responder"}, []string{"json"}},
		{"workflows/council.md", []string{"sprint", "start"}, []string{"json"}},
		{"workflows/council.md", []string{"sprint", "goal-review"}, []string{"goal", "before", "after", "reviewer", "outcome", "json"}},
		{"workflows/council.md", []string{"sprint", "close"}, []string{"carryover", "json"}},
		{"workflows/align-plan.md", []string{"unlink"}, []string{"type"}},
		{"workflows/align-plan.md", []string{"update"}, []string{"order", "priority", "severity"}},
		{"workflows/align-plan.md", []string{"sprint", "reorder"}, nil},
		{"workflows/align-plan.md", []string{"status", "set"}, []string{"reason"}},
		{"workflows/whats-next.md", []string{"question", "list"}, []string{"status", "limit", "json"}},
		{"workflows/whats-next.md", []string{"sprint", "backlog"}, []string{"all", "json"}},
	}

	for _, tc := range cases {
		name := strings.Join(tc.path, " ")
		t.Run(tc.doc+" "+name, func(t *testing.T) {
			cmd, _, err := cli.RootCmd.Find(tc.path)
			require.NoError(t, err)
			require.NotNil(t, cmd)
			require.Equal(t, tc.path[len(tc.path)-1], cmd.Name(), "documented command `shark %s` does not exist", name)

			raw, err := os.ReadFile(filepath.Join(skill, filepath.FromSlash(tc.doc)))
			require.NoError(t, err)
			doc := strings.Join(strings.Fields(string(raw)), " ")
			assert.Contains(t, doc, "shark "+name, "%s no longer documents `shark %s`", tc.doc, name)

			for _, flag := range tc.flags {
				assert.NotNilf(t, cmd.Flag(flag), "`shark %s` has no --%s flag", name, flag)
			}
		})
	}
}
