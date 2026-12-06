package commands

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// jsonReachableCalls conservatively records calls reachable when JSON is true.
// Unknown conditions take both paths, so only the known JSON guard can prove
// that a render is human-only.
func jsonReachableCalls(fn *ast.FuncDecl) map[token.Pos]bool {
	calls := make(map[token.Pos]bool)
	if fn != nil && fn.Body != nil {
		if hasGoto(fn.Body) {
			markJSONCalls(fn.Body, calls)
			return calls
		}
		jsonBlock(fn.Body.List, calls)
	}
	return calls
}

// Labels make simple lexical fallthrough insufficient. Treat all calls as
// JSON-reachable if a goto exists rather than guessing at its target.
func hasGoto(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if branch, ok := n.(*ast.BranchStmt); ok && branch.Tok == token.GOTO {
			found = true
		}
		return true
	})
	return found
}

func jsonBlock(stmts []ast.Stmt, calls map[token.Pos]bool) bool {
	for _, stmt := range stmts {
		if !jsonStmt(stmt, calls) {
			return false
		}
	}
	return true
}

func jsonStmt(stmt ast.Stmt, calls map[token.Pos]bool) bool {
	switch s := stmt.(type) {
	case *ast.ReturnStmt:
		markJSONCalls(s, calls)
		return false
	case *ast.BlockStmt:
		return jsonBlock(s.List, calls)
	case *ast.IfStmt:
		return jsonIf(s, calls)
	default:
		// Loops, switches and other constructs may execute or fall through.
		// Mark all their calls unless a recognized enclosing guard excludes them.
		markJSONCalls(s, calls)
		return true
	}
}

func jsonIf(s *ast.IfStmt, calls map[token.Pos]bool) bool {
	if s.Init != nil {
		markJSONCalls(s.Init, calls)
	}
	markJSONCalls(s.Cond, calls)
	known, value := jsonCondition(s.Cond)
	thenFalls, elseFalls := false, false
	if !known || value {
		thenFalls = jsonBlock(s.Body.List, calls)
	}
	if !known || !value {
		elseFalls = s.Else == nil || jsonStmt(s.Else, calls)
	}
	return thenFalls || elseFalls
}

func jsonCondition(expr ast.Expr) (bool, bool) {
	if p, ok := expr.(*ast.ParenExpr); ok {
		return jsonCondition(p.X)
	}
	if u, ok := expr.(*ast.UnaryExpr); ok && u.Op == token.NOT {
		known, value := jsonCondition(u.X)
		return known, !value
	}
	field, ok := expr.(*ast.SelectorExpr)
	if !ok || field.Sel.Name != "JSON" {
		return false, false
	}
	config, ok := field.X.(*ast.SelectorExpr)
	if !ok || config.Sel.Name != "GlobalConfig" {
		return false, false
	}
	pkg, ok := config.X.(*ast.Ident)
	return ok && pkg.Name == "cli", true
}

func markJSONCalls(node ast.Node, calls map[token.Pos]bool) {
	ast.Inspect(node, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			calls[call.Pos()] = true
		}
		return true
	})
}

func TestB108JSONReachabilityControlFlow(t *testing.T) {
	cases := []struct {
		name, body string
		reachable  bool
	}{
		{"early return", `if cli.GlobalConfig.JSON { return }; render()`, false},
		{"else", `if cli.GlobalConfig.JSON { return } else { render() }`, false},
		{"unknown condition", `if unknown { return }; render()`, true},
		{"negated guard", `if !cli.GlobalConfig.JSON { render() }`, false},
		{"nested loop", `if other { for x := range xs { render(x) } }`, true},
		{"human nested loop", `if !cli.GlobalConfig.JSON { for x := range xs { render(x) } }`, false},
		{"goto fails closed", `if cli.GlobalConfig.JSON { goto human; return }; human: render()`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), "flow.go", "package p\nfunc sample() { "+tc.body+" }", 0)
			if err != nil {
				t.Fatal(err)
			}
			fn := findFunc(f, "sample")
			reachable := jsonReachableCalls(fn)
			var pos token.Pos
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if ok && id.Name == "render" {
					pos = call.Pos()
				}
				return true
			})
			if pos == token.NoPos || reachable[pos] != tc.reachable {
				t.Fatalf("render reachability = %t, want %t", reachable[pos], tc.reachable)
			}
		})
	}
}
