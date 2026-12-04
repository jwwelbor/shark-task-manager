package commands

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB108ReapWarningsFollowSuccessfulIngest(t *testing.T) {
	t.Run("apply", func(t *testing.T) {
		d := findProdDeclaration(t, "runApplyResult")
		assertB108GuardedReapWarning(t, d)
		body := readProdDeclaration(t, "runApplyResult")
		ingestErr := strings.Index(body, "result, err := applyResultFromCLI(")
		guard := strings.Index(body, "if err := reapCreatedCheckout(")
		out := strings.Index(body, "return cli.OutputJSON(")
		require.GreaterOrEqual(t, ingestErr, 0)
		require.Greater(t, guard, ingestErr)
		require.Contains(t, body[ingestErr:guard], "if err != nil {\n\t\treturn err\n\t}")
		require.Greater(t, out, guard)
	})
	t.Run("resume", func(t *testing.T) {
		d := findProdDeclaration(t, "reapAfterResume")
		assertB108GuardedReapWarning(t, d)
		require.Contains(t, readProdDeclaration(t, "reapAfterResume"), "if !out.transitionApplied {\n\t\treturn\n\t}")
		body := readProdDeclaration(t, "runResumeRun")
		guard := strings.Index(body, "reapAfterResume(")
		require.Greater(t, guard, strings.LastIndex(body, "return fmt.Errorf(\"resume gate ingestion failed:"))
		require.Greater(t, strings.Index(body, "return cli.OutputJSON("), guard)
	})
}

func assertB108GuardedReapWarning(t *testing.T, d prodDeclaration) {
	t.Helper()
	const warning = `fmt.Fprintf(os.Stderr, "warning: %v\n", err)`
	var matches int
	for _, stmt := range d.node.Body.List {
		branch, ok := stmt.(*ast.IfStmt)
		if !ok || branch.Init == nil {
			continue
		}
		if !strings.HasPrefix(b108SourceNode(d, branch.Init), "err := reapCreatedCheckout(") {
			continue
		}
		matches++
		require.Equal(t, "err != nil", b108SourceNode(d, branch.Cond))
		require.Nil(t, branch.Else)
		require.Len(t, branch.Body.List, 1)
		require.Equal(t, "_, _ = "+warning, b108SourceNode(d, branch.Body.List[0]))
		pos := d.positions.Position(branch.Body.List[0].Pos())
		require.NotEmpty(t, rationaleFor(d.file, d.positions, d.src, pos))
	}
	require.Equal(t, 1, matches)
}

func b108SourceNode(d prodDeclaration, node ast.Node) string {
	start := d.positions.Position(node.Pos()).Offset
	end := d.positions.Position(node.End()).Offset
	return string(d.src[start:end])
}
