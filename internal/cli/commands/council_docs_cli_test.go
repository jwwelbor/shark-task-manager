package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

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
	shellFlagRe = regexp.MustCompile(`^--([a-z][a-z0-9-]*)`)
	altFlagRe   = regexp.MustCompile(`^--<([a-z][a-z0-9-|]*)>`)
	altPathRe   = regexp.MustCompile(`^<([a-z][a-z0-9-]*(?:\|[a-z][a-z0-9-]*)+)>$`)
	wordTokenRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// CC-059: extract `shark ...` invocations directly from the council markdown
// docs (including backslash-continued lines and wrapped paragraph spans) and
// verify every command and flag exists on the real Cobra CLI tree.
func TestCouncilProcedures_NameFlagsThatTheCLIAccepts(t *testing.T) {
	skill := filepath.Join(findRepoRootForInteractionTest(t),
		"internal", "sharkdata", "default_data", "skills", "shark-attack")
	docs := []string{
		"workflows/deliberate.md",
		"context/client-escalation.md",
		"workflows/council.md",
		"workflows/align-plan.md",
		"workflows/whats-next.md",
		"workflows/resume.md",
	}

	var extracted []docCommand
	for _, doc := range docs {
		raw, err := os.ReadFile(filepath.Join(skill, filepath.FromSlash(doc)))
		require.NoError(t, err)
		docCmds, err := extractSharkCommands(doc, string(raw))
		require.NoErrorf(t, err, "extract commands from %s", doc)
		require.NotEmptyf(t, docCmds, "expected shark commands in %s", doc)
		extracted = append(extracted, docCmds...)
	}

	assertRequiredDocCommands(t, extracted, skill)

	for i, dc := range extracted {
		name := fmt.Sprintf("%s:%d:%s", dc.doc, i, strings.Join(dc.path, "_"))
		t.Run(name, func(t *testing.T) {
			verifyDocCommand(t, dc)
		})
	}
}

func assertRequiredDocCommands(t *testing.T, extracted []docCommand, skill string) {
	t.Helper()
	assertDocCommandPresent(t, extracted, "workflows/deliberate.md", "question update", "blocking")
	assertDocCommandPresent(t, extracted, "workflows/deliberate.md", "question open-by-responder", "json")
	assertDocCommandPresent(t, extracted, "workflows/deliberate.md", "related-docs add", "tech-debt")
	assertDocCommandPresent(t, extracted, "context/client-escalation.md", "question create", "description")
	assertDocCommandPresent(t, extracted, "workflows/whats-next.md", "list", "")
	assertDocCommandPresent(t, extracted, "workflows/whats-next.md", "idea list", "json")
	assertDocCommandPresent(t, extracted, "workflows/council.md", "sprint add", "json")
	assertDocCommandPresent(t, extracted, "workflows/resume.md", "notes add", "type")
	assertDocCommandPresent(t, extracted, "workflows/resume.md", "get", "json")
	for _, et := range []string{"epic", "feature", "task", "bug", "change", "td"} {
		assertDocCommandPresent(t, extracted, "workflows/resume.md", et+" notes", "type")
	}

	whatsNextRaw, err := os.ReadFile(filepath.Join(skill, "workflows", "whats-next.md"))
	require.NoError(t, err)
	assert.Contains(t, string(whatsNextRaw), "shark list changes --json")
	assert.Contains(t, string(whatsNextRaw), "shark idea list --json")
	cmdName, epicKey, featureKey, err := ParseListArgs([]string{"changes"})
	require.NoError(t, err)
	assert.Equal(t, "change", cmdName)
	assert.Nil(t, epicKey)
	assert.Nil(t, featureKey)
}

func extractSharkCommands(doc, raw string) ([]docCommand, error) {
	joined := joinLineContinuations(raw)
	var out []docCommand
	for _, rawSnippet := range collectSharkSnippets(joined) {
		for _, snippet := range expandCommandAlternation(rawSnippet) {
			tokens := strings.Fields(snippet)
			if len(tokens) < 2 || tokens[0] != "shark" {
				continue
			}
			path, flags, err := splitCommandAndFlags(tokens[1:])
			if err != nil {
				return nil, fmt.Errorf("%s (%q): %w", doc, snippet, err)
			}
			if len(path) == 0 {
				continue
			}
			out = append(out, docCommand{doc: doc, path: path, flags: flags})
		}
	}
	return out, nil
}

func expandCommandAlternation(snippet string) []string {
	tokens := strings.Fields(snippet)
	if len(tokens) < 3 || tokens[0] != "shark" || !wordTokenRe.MatchString(tokens[2]) {
		return []string{snippet}
	}
	m := altPathRe.FindStringSubmatch(tokens[1])
	if m == nil {
		return []string{snippet}
	}
	rest := strings.Join(tokens[2:], " ")
	alts := strings.Split(m[1], "|")
	out := make([]string, 0, len(alts))
	for _, alt := range alts {
		out = append(out, "shark "+alt+" "+rest)
	}
	return out
}

func joinLineContinuations(raw string) string {
	return strings.ReplaceAll(raw, "\\\n", " ")
}

func collectSharkSnippets(text string) []string {
	var snippets, para []string
	inFence := false
	flush := func() {
		if len(para) == 0 {
			return
		}
		snippets = append(snippets, extractBacktickShark(strings.Join(para, " "))...)
		para = nil
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			flush()
			inFence = !inFence
			continue
		}
		if inFence {
			if strings.HasPrefix(trimmed, "shark ") {
				snippets = append(snippets, stripInlineComment(trimmed))
			}
			continue
		}
		if trimmed == "" {
			flush()
			continue
		}
		para = append(para, trimmed)
	}
	flush()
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

func splitCommandAndFlags(tokens []string) ([]string, []string, error) {
	var path, flags []string
	inPath := true
	for _, tok := range tokens {
		tok = strings.Trim(tok, "[](),;.")
		if strings.HasPrefix(tok, "--") {
			inPath = false
			parsed, err := extractFlagsFromToken(tok)
			if err != nil {
				return nil, nil, err
			}
			flags = append(flags, parsed...)
			continue
		}
		isPlanRoot := len(path) == 1 && path[0] == "plan" && isPlanRootWord(tok)
		if inPath && !isPlanRoot && wordTokenRe.MatchString(tok) && !isPlaceholderArg(tok) {
			path = append(path, tok)
			continue
		}
		inPath = false
	}
	return path, flags, nil
}

func extractFlagsFromToken(tok string) ([]string, error) {
	if m := altFlagRe.FindStringSubmatch(tok); m != nil {
		alts := strings.Split(m[1], "|")
		for _, alt := range alts {
			if !wordTokenRe.MatchString(alt) {
				return nil, fmt.Errorf("invalid alternation flag %q in %q", alt, tok)
			}
		}
		return alts, nil
	}
	if m := shellFlagRe.FindStringSubmatch(tok); m != nil {
		return []string{m[1]}, nil
	}
	return nil, fmt.Errorf("unrecognized flag token %q", tok)
}

// isPlanRootWord accepts the root arguments `shark plan` takes, which are not
// subcommands. A misspelled one stays in the path and fails the lookup.
func isPlanRootWord(tok string) bool {
	_, standalone := parseStandaloneCollection(tok)
	return standalone || tok == "sprint"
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
		assert.NotNilf(t, cmd.Flag(flag),
			"%s: `shark %s` has no --%s flag", dc.doc, name, flag)
	}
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
