package commands

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
)

type docCommand struct {
	doc   string
	path  []string
	flags []string
}

var (
	shellFlagRe = regexp.MustCompile(`--([a-z][a-z0-9-]*)`)
	wordTokenRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// CC-059: extract `shark ...` invocations directly from the council markdown
// docs (including backslash-continued lines) and verify every command and flag
// exists on the real Cobra CLI tree.
func TestCouncilProcedures_NameFlagsThatTheCLIAccepts(t *testing.T) {
	skill := filepath.Join(findRepoRootForInteractionTest(t),
		"internal", "sharkdata", "default_data", "skills", "shark-attack")
	docs := []string{
		"workflows/deliberate.md",
		"context/client-escalation.md",
		"workflows/council.md",
		"workflows/align-plan.md",
		"workflows/whats-next.md",
	}

	var extracted []docCommand
	for _, doc := range docs {
		raw, err := os.ReadFile(filepath.Join(skill, filepath.FromSlash(doc)))
		require.NoError(t, err)
		extracted = append(extracted, extractSharkCommands(doc, string(raw))...)
	}
	require.NotEmpty(t, extracted, "expected shark commands in council docs")

	// Also assert key newly added or previously missed commands/flags appear in the docs.
	assertDocCommandPresent(t, extracted, "workflows/deliberate.md", "question update", "blocking")
	assertDocCommandPresent(t, extracted, "context/client-escalation.md", "question create", "description")
	assertDocCommandPresent(t, extracted, "workflows/whats-next.md", "list", "")
	assertDocCommandPresent(t, extracted, "workflows/council.md", "sprint add", "json")
	whatsNextRaw, err := os.ReadFile(filepath.Join(skill, "workflows", "whats-next.md"))
	require.NoError(t, err)
	assert.Contains(t, string(whatsNextRaw), "shark list changes --json")
	listCmd, rest, err := cli.RootCmd.Find([]string{"list", "changes"})
	require.NoError(t, err)
	require.Equal(t, "list", listCmd.Name())
	assert.Equal(t, []string{"changes"}, rest)
	assert.Contains(t, listCmd.Long, "change / changes")

	for _, dc := range extracted {
		verifyDocCommand(t, dc)
	}
}

func extractSharkCommands(doc, raw string) []docCommand {
	joined := joinLineContinuations(raw)
	var out []docCommand
	for _, snippet := range collectSharkSnippets(joined) {
		tokens := strings.Fields(snippet)
		if len(tokens) < 2 || tokens[0] != "shark" {
			continue
		}
		path, flags := splitCommandAndFlags(tokens[1:])
		if len(path) == 0 {
			continue
		}
		out = append(out, docCommand{doc: doc, path: path, flags: flags})
	}
	return out
}

func joinLineContinuations(raw string) string {
	return strings.ReplaceAll(raw, "\\\n", " ")
}

func collectSharkSnippets(text string) []string {
	var snippets []string
	inFence := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			if strings.HasPrefix(trimmed, "shark ") {
				snippets = append(snippets, stripInlineComment(trimmed))
			}
			continue
		}
		snippets = append(snippets, extractBacktickShark(line)...)
	}
	return snippets
}

func stripInlineComment(line string) string {
	if i := strings.Index(line, " # "); i != -1 {
		return strings.TrimSpace(line[:i])
	}
	if i := strings.Index(line, "  #"); i != -1 {
		return strings.TrimSpace(line[:i])
	}
	return line
}

func extractBacktickShark(line string) []string {
	var out []string
	parts := strings.Split(line, "`")
	for i := 1; i < len(parts); i += 2 {
		s := strings.TrimSpace(parts[i])
		if strings.HasPrefix(s, "shark ") {
			out = append(out, s)
		}
	}
	return out
}

func splitCommandAndFlags(tokens []string) ([]string, []string) {
	var path, flags []string
	inPath := true
	for _, tok := range tokens {
		tok = strings.Trim(tok, "[](),;.")
		if strings.HasPrefix(tok, "--") {
			inPath = false
			if m := shellFlagRe.FindStringSubmatch(tok); m != nil && !strings.Contains(m[1], "|") {
				flags = append(flags, m[1])
			}
			continue
		}
		if inPath && wordTokenRe.MatchString(tok) && !isPlaceholderArg(tok) {
			path = append(path, tok)
			continue
		}
		inPath = false
	}
	return path, flags
}

func isPlaceholderArg(tok string) bool {
	return tok == "bugs" || tok == "changes" || tok == "tech-debt" || tok == "client" || tok == "council"
}

func verifyDocCommand(t *testing.T, dc docCommand) {
	t.Helper()
	name := strings.Join(dc.path, " ")
	cmd, _, err := cli.RootCmd.Find(dc.path)
	if !assert.NoErrorf(t, err, "%s: shark %s lookup failed", dc.doc, name) || !assert.NotNil(t, cmd) {
		return
	}
	// Accept Cobra single-word aliases or exact command names.
	expected := dc.path[len(dc.path)-1]
	assert.Truef(t, cmd.Name() == expected || cmd.HasAlias(expected),
		"%s: documented command `shark %s` resolved to `%s`", dc.doc, name, cmd.Name())
	for _, flag := range dc.flags {
		assert.NotNilf(t, lookupFlag(cmd, flag),
			"%s: `shark %s` has no --%s flag", dc.doc, name, flag)
	}
}

func lookupFlag(cmd *cobra.Command, name string) interface{} {
	if f := cmd.Flag(name); f != nil {
		return f
	}
	return cmd.InheritedFlags().Lookup(name)
}

func assertDocCommandPresent(t *testing.T, all []docCommand, doc, cmdName, flag string) {
	t.Helper()
	for _, dc := range all {
		if dc.doc != doc || strings.Join(dc.path, " ") != cmdName {
			continue
		}
		if flag == "" {
			return
		}
		for _, f := range dc.flags {
			if f == flag {
				return
			}
		}
	}
	assert.Failf(t, "missing documented command", "%s must document `shark %s` with flag --%s", doc, cmdName, flag)
}
