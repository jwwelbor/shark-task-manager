package commands

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

func TestB108R13_01ProductionDispatcherMap(t *testing.T) {
	dispatchers := defaultDispatchers()
	require.Len(t, dispatchers, 6)
	require.IsType(t, &runner.ClaudeDispatcher{}, dispatchers[""])
	require.Same(t, dispatchers[""], dispatchers["anthropic"])
	require.Same(t, dispatchers[""], dispatchers["claude"])
	require.IsType(t, &runner.CodexDispatcher{}, dispatchers["codex"])
	require.Same(t, dispatchers["codex"], dispatchers["openai"])
	require.IsType(t, &runner.AgyDispatcher{}, dispatchers["agy"])
	require.NotContains(t, dispatchers, "unknown-provider")
}

func TestB108RunBothConstructorsUsePreparedControllerDependencies(t *testing.T) {
	constructions, literals := collectB108ControllerConstruction(t)
	require.ElementsMatch(t, []string{"launch", "runChild"}, constructions)
	require.Equal(t, []string{"controllerDeps"}, literals)
	checkB108PrepareBuildsGateIngestBeforeClaim(t)

	fields := b108LiteralFields(t, "controllerDeps", "runner", "RunControllerDeps")
	for name, expected := range map[string]string{
		"GateIngest": "w.gateIngest", "HarnessResolver": "cli.GetHarnessResolver()",
		"Dispatchers":     "w.dispatchers",
		"PromptAssembler": "dispatchPromptAssembler(entityType)", "RunChild": "s.runChild",
		"QuestionResponses": "buildQuestionResponsePersister(entityType)",
	} {
		require.Equal(t, expected, fields[name], "controller dependency %s", name)
	}
}

func TestB108RunReadsHarnessFlagsAndForwardsEffectiveIdentity(t *testing.T) {
	parsed, call := findB108AssignmentAndCall(t, "shortCircuit", "s", "harness", "", "harnessOverrideFromFlags")
	require.NotEqual(t, token.NoPos, parsed)
	require.NotEqual(t, token.NoPos, call)
	fields := b108LiteralFields(t, "runOptions", "runner", "RunOptions")
	require.Equal(t, "s.harness", fields["HarnessOverride"])
	require.Equal(t, "s.obs", fields["Observability"])
	require.Equal(t, "projectRoot", fields["ProjectRoot"])
	require.Equal(t, "s.runID", fields["RunID"])
}

func checkB108PrepareBuildsGateIngestBeforeClaim(t *testing.T) {
	t.Helper()
	prepared, preflight := findB108AssignmentAndCall(t, "prepare", "w", "gateIngest", "s", "preflightAndClaim")
	require.NotEqual(t, token.NoPos, prepared, "prepare must assign the gate coordinator")
	require.NotEqual(t, token.NoPos, preflight, "prepare must reach preflight and claim")
	require.Less(t, prepared, preflight)
}

func findB108AssignmentAndCall(t *testing.T, declaration, assignedReceiver, field, callReceiver, callName string) (token.Pos, token.Pos) {
	t.Helper()
	f := findProdDeclaration(t, declaration)
	var assignment, call token.Pos
	ast.Inspect(f.node, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if b108Selector(lhs, assignedReceiver, field) && b108WiringAssignment(n, field) {
					assignment = lhs.Pos()
				}
			}
		case *ast.CallExpr:
			if b108Callee(n, callReceiver, callName) {
				call = n.Pos()
			}
		}
		return true
	})
	return assignment, call
}

func b108WiringAssignment(n *ast.AssignStmt, field string) bool {
	if len(n.Rhs) != 1 {
		return false
	}
	call, ok := n.Rhs[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	switch field {
	case "gateIngest":
		return b108Callee(call, "", "buildRunControllerGateIngestDeps") && b108Identifier(call.Args[0], "ctx")
	case "harness":
		return b108Callee(call, "", "harnessOverrideFromFlags") && b108Identifier(call.Args[0], "cmd")
	}
	return false
}

func b108LiteralFields(t *testing.T, declaration, pkg, literal string) map[string]string {
	t.Helper()
	f := findProdDeclaration(t, declaration)
	fields := make(map[string]string)
	ast.Inspect(f.node, func(node ast.Node) bool {
		n, ok := node.(*ast.CompositeLit)
		if !ok || !b108Selector(n.Type, pkg, literal) {
			return true
		}
		for _, element := range n.Elts {
			entry := element.(*ast.KeyValueExpr)
			first := f.positions.Position(entry.Value.Pos()).Offset
			last := f.positions.Position(entry.Value.End()).Offset
			fields[entry.Key.(*ast.Ident).Name] = string(f.src[first:last])
		}
		return false
	})
	return fields
}

func collectB108ControllerConstruction(t *testing.T) ([]string, []string) {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var construction, literals []string
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		require.NoError(t, err)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			calls, count := inspectB108ConstructorCalls(t, fn)
			construction = append(construction, calls...)
			for range count {
				literals = append(literals, fn.Name.Name)
			}
		}
	}
	return construction, literals
}

func inspectB108ConstructorCalls(t *testing.T, fn *ast.FuncDecl) ([]string, int) {
	t.Helper()
	var calls []string
	var literals int
	ast.Inspect(fn, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CallExpr:
			if b108Callee(n, "runner", "NewRunController") {
				calls = append(calls, fn.Name.Name)
				require.Len(t, n.Args, 1, fn.Name.Name)
				deps, ok := n.Args[0].(*ast.CallExpr)
				require.True(t, ok, "%s must use the shared production controller dependencies", fn.Name.Name)
				require.True(t, b108Callee(deps, "s", "controllerDeps"), fn.Name.Name)
			}
		case *ast.CompositeLit:
			if b108Selector(n.Type, "runner", "RunControllerDeps") {
				literals++
			}
		}
		return true
	})
	return calls, literals
}

func b108Callee(call *ast.CallExpr, receiver, name string) bool {
	if receiver == "" {
		return b108Identifier(call.Fun, name)
	}
	return b108Selector(call.Fun, receiver, name)
}

func b108Selector(expression ast.Expr, receiver, name string) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	return ok && selector.Sel.Name == name && b108Identifier(selector.X, receiver)
}

func b108Identifier(expression ast.Expr, name string) bool {
	id, ok := expression.(*ast.Ident)
	return ok && id.Name == name
}

func TestB108TC312ScansSplitRunAndNextSources(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") || !isB108DispatchSource(path) {
			continue
		}
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, forbidden := range []string{"/open-by-responder", "/blocking-for", "E38", "QuestionBlocker.Create", "QuestionBlocker.Update"} {
			require.NotContains(t, string(raw), forbidden, path)
		}
	}
}

func isB108DispatchSource(path string) bool {
	return strings.HasPrefix(path, "run") || strings.HasPrefix(path, "next") || path == "dispatch_prompt.go"
}
