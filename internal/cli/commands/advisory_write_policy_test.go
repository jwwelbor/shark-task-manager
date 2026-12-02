package commands

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// B108 class implicit-advisory-write-error-discard: a diagnostic written after
// the primary result is determined must discard its write error explicitly
// (`_, _ = fmt.Fprint*`) with a local rationale (coding-standards §Error Handling).
// The errcheck config excludes fmt.Fprint*, so only this guard can tell the two apart.

type advisorySite struct {
	file, fn, marker string
}

// advisorySites lists the fixed fingerprints. The run.go release/worktree-removal
// sites and the next.go placeholder warning are still open (see B108 evidence,
// "Revision 17 development"): editing those files trips whole-file limits.
var advisorySites = []advisorySite{
	{"sprint_assignment.go", "addSingleSprintEntity", "cmd.ErrOrStderr()"},
	{"sharkdata_cmd.go", "runSharkInstallData", "failed to update .sharkconfig.json"},
	{"sharkdata_cmd.go", "runSharkUpgrade", "failed to compute overrides status"},
	{"sprint_lifecycle.go", "runSprintStart", "items have no sprint order"},
}

func isFmtPrint(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "fmt" && (strings.HasPrefix(sel.Sel.Name, "Fprint") || strings.HasPrefix(sel.Sel.Name, "Print"))
}

func isBlank(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "_"
}

// stmtCall returns the call of a statement and whether it is a `_, _ =` discard.
func stmtCall(n ast.Node) (call *ast.CallExpr, discarded bool) {
	switch st := n.(type) {
	case *ast.ExprStmt:
		call, _ = st.X.(*ast.CallExpr)
	case *ast.AssignStmt:
		if len(st.Rhs) == 1 {
			call, _ = st.Rhs[0].(*ast.CallExpr)
		}
		discarded = len(st.Lhs) == 2 && isBlank(st.Lhs[0]) && isBlank(st.Lhs[1])
	}
	return call, discarded
}

// hasRationale reports whether a comment ending within 3 lines above the call mentions the discard.
func hasRationale(fset *token.FileSet, f *ast.File, line int) bool {
	for _, cg := range f.Comments {
		end := fset.Position(cg.End()).Line
		if end < line && line-end <= 3 && strings.Contains(strings.ToLower(cg.Text()), "discard") {
			return true
		}
	}
	return false
}

func findFunc(f *ast.File, name string) *ast.FuncDecl {
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == name {
			return fd
		}
	}
	return nil
}

// checkAdvisorySite returns the number of matching writes and a list of policy violations.
func checkAdvisorySite(t *testing.T, src []byte, s advisorySite) (int, []string) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, s.file, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", s.file, err)
	}
	fd := findFunc(f, s.fn)
	if fd == nil {
		return 0, nil
	}
	var found int
	var problems []string
	ast.Inspect(fd, func(n ast.Node) bool {
		call, discarded := stmtCall(n)
		if call == nil || !isFmtPrint(call) {
			return true
		}
		text := string(src[fset.Position(call.Pos()).Offset:fset.Position(call.End()).Offset])
		if !strings.Contains(text, s.marker) {
			return true
		}
		found++
		switch {
		case !discarded:
			problems = append(problems, "bare write without explicit `_, _ =` discard: "+s.marker)
		case !hasRationale(fset, f, fset.Position(call.Pos()).Line):
			problems = append(problems, "explicit discard without rationale comment: "+s.marker)
		}
		return true
	})
	return found, problems
}

func readProdSource(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestB108_AdvisoryWritesDiscardExplicitlyWithRationale(t *testing.T) {
	for _, s := range advisorySites {
		n, problems := checkAdvisorySite(t, readProdSource(t, s.file), s)
		if n != 1 {
			t.Errorf("%s %s %q: expected exactly 1 matching write, found %d", s.file, s.fn, s.marker, n)
		}
		for _, p := range problems {
			t.Errorf("%s %s: %s", s.file, s.fn, p)
		}
	}
}

// Counterfactual: restoring the bare call or dropping the rationale must fail the guard.
func TestB108_AdvisoryGuardCounterfactuals(t *testing.T) {
	for _, s := range advisorySites {
		src := string(readProdSource(t, s.file))
		bare := strings.ReplaceAll(src, "_, _ = fmt.", "fmt.")
		if _, p := checkAdvisorySite(t, []byte(bare), s); len(p) == 0 {
			t.Errorf("%s %q: bare-call overlay not detected", s.file, s.marker)
		}
		norat := strings.ReplaceAll(strings.ReplaceAll(src, "discarded", "kept"), "discard", "keep")
		if _, p := checkAdvisorySite(t, []byte(norat), s); len(p) == 0 {
			t.Errorf("%s %q: rationale-removal overlay not detected", s.file, s.marker)
		}
	}
}
