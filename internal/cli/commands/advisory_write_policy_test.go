package commands

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// B108 class implicit-advisory-write-error-discard: a diagnostic written after
// the primary result is determined must discard its write error explicitly
// (`_, _ = fmt.Fprint*`) with a local rationale (coding-standards §Error Handling).
// The errcheck config excludes fmt.Fprint*, so only this guard can tell the two apart.

// A declaration and its format distinguish the two identical reap warnings
// even when either one moves to another file.
type advisorySite struct {
	fn, marker string
}

var advisorySites = []advisorySite{
	{"addSingleSprintEntity", "cmd.ErrOrStderr()"},
	{"runSharkInstallData", "failed to update .sharkconfig.json"},
	{"runSharkUpgrade", "failed to compute overrides status"},
	{"runSprintStart", "items have no sprint order"},
	{"warnUnresolvedPlaceholdersToStderr", "unresolved placeholders"},
	{"teardown", "failed to release run claim"},
	{"cleanup", "warning: %v"},
	{"cleanup", "release checkout creator lock"},
	{"retainForResume", "recovery state for"},
	{"retainForResume", "has an outstanding research transition"},
	{"retainForResume", "claim %s for a new active session"},
	{"runApplyResult", "warning: %v"},
	{"reapAfterResume", "warning: %v"},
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
	case *ast.DeferStmt:
		call = st.Call
	case *ast.GoStmt:
		call = st.Call
	case *ast.AssignStmt:
		if len(st.Rhs) == 1 {
			call, _ = st.Rhs[0].(*ast.CallExpr)
		}
		discarded = len(st.Lhs) == 2 && isBlank(st.Lhs[0]) && isBlank(st.Lhs[1])
	}
	return call, discarded
}

// rationaleFor requires the comment to precede this write directly.
func rationaleFor(file *ast.File, fset *token.FileSet, src []byte, stmt token.Position) string {
	for _, comment := range file.Comments {
		end := fset.Position(comment.End())
		if end.Offset >= stmt.Offset || stmt.Line-end.Line > 3 {
			continue
		}
		if !strings.Contains(strings.ToLower(comment.Text()), "discard") || strings.TrimSpace(string(src[end.Offset:stmt.Offset])) != "" {
			continue
		}
		return string(src[fset.Position(comment.Pos()).Offset:end.Offset])
	}
	return ""
}

func findFunc(f *ast.File, name string) *ast.FuncDecl {
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == name {
			return fd
		}
	}
	return nil
}

type advisoryWrite struct {
	text          string
	line          string
	rationale     string
	discarded     bool
	jsonReachable bool
	humanHelper   bool
	stderr        bool
}

func writesStderr(call *ast.CallExpr) bool {
	if len(call.Args) == 0 {
		return false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !strings.HasPrefix(selector.Sel.Name, "Fprint") {
		return false
	}
	arg, ok := call.Args[0].(*ast.SelectorExpr)
	if !ok || arg.Sel.Name != "Stderr" {
		return false
	}
	pkg, ok := arg.X.(*ast.Ident)
	return ok && pkg.Name == "os"
}

func advisoryWrites(t *testing.T, src []byte, fn string) []advisoryWrite {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, fn+".go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", fn, err)
	}
	var writes []advisoryWrite
	decl := findFunc(f, fn)
	reachable := jsonReachableCalls(decl)
	ast.Inspect(decl, func(n ast.Node) bool {
		call, discarded := stmtCall(n)
		if call == nil {
			return true
		}
		helper, isHelper := call.Fun.(*ast.Ident)
		isHelper = isHelper && helper.Name == "printConfigUpdateMessage"
		if !isFmtPrint(call) && !isHelper {
			return true
		}
		start := fset.Position(call.Pos())
		end := fset.Position(call.End())
		stmt := fset.Position(n.Pos())
		line := string(src[stmt.Offset:end.Offset])
		rationale := rationaleFor(f, fset, src, stmt)
		writes = append(writes, advisoryWrite{string(src[start.Offset:end.Offset]), line, rationale, discarded, reachable[call.Pos()], isHelper, writesStderr(call)})
		return true
	})
	return writes
}

func advisoryPolicyProblems(writes []advisoryWrite, site advisorySite) (int, []string) {
	var count int
	var problems []string
	allowedRenders := map[string]int{}
	for text := range adminResultWrites[site.fn] {
		allowedRenders[text] = 1
	}
	for _, write := range writes {
		if jsonAdminStdout(write, site.fn) {
			problems = append(problems, "stdout write reachable in JSON mode: "+write.text)
			continue
		}
		if write.humanHelper {
			if unapprovedHumanHelper(site.fn) {
				problems = append(problems, "unapproved stdout helper: "+write.text)
			}
			continue
		}
		matched := strings.Contains(write.text, site.marker)
		if matched {
			count++
		} else if outsideAdvisoryPolicy(write, site.fn, allowedRenders) {
			continue
		}
		switch {
		case !write.discarded:
			problems = append(problems, "bare write without explicit discard: "+write.text)
		case write.rationale == "":
			problems = append(problems, "explicit discard without a local reason: "+write.text)
		}
	}
	return count, problems
}

func unapprovedHumanHelper(fn string) bool {
	return fn != "runSharkInstallData" && fn != "runSharkUpgrade"
}

func jsonAdminStdout(write advisoryWrite, fn string) bool {
	return (fn == "runSharkInstallData" || fn == "runSharkUpgrade") &&
		write.jsonReachable && (write.humanHelper || !write.stderr)
}

func outsideAdvisoryPolicy(write advisoryWrite, fn string, allowedRenders map[string]int) bool {
	if fn == "cleanup" && strings.Contains(write.text, "bug worktree retained for evidence and review") {
		return true
	}
	// Each admin exemption names one exact primary render occurrence. A second
	// identical diagnostic at another AST site remains subject to this guard.
	if allowedRenders[write.text] == 0 {
		return false
	}
	allowedRenders[write.text]--
	return true
}

var adminResultWrites = map[string]map[string]bool{
	"runSharkInstallData": {
		`fmt.Printf("Content bundle already exists at %s. Run 'shark admin upgrade' to refresh.\n", dest)`: true,
		`fmt.Printf("Extracted content bundle to %s\n", dest)`:                                             true,
		`fmt.Println("Disk files now take precedence over embedded defaults on a per-file basis.")`:        true,
	},
	"runSharkUpgrade": {
		`fmt.Printf("%s:\n", prefix)`:                                            true,
		`fmt.Printf("  added:     %d\n", len(summary.Added))`:                    true,
		`fmt.Printf("  updated:   %d\n", len(summary.Updated))`:                  true,
		`fmt.Printf("  unchanged: %d\n", len(summary.Unchanged))`:                true,
		`fmt.Printf("  overrides skipped: %d\n", len(summary.SkippedOverrides))`: true,
		`fmt.Printf("  overrides: %s (run 'shark admin overrides status' for detail)\n",
		formatOverridesSummaryCounts(overridesReport.Summary))`: true,
		`fmt.Printf("  + %s\n", p)`:                     true,
		`fmt.Printf("  ~ %s\n", p)`:                     true,
		`fmt.Println("\n(dry run — no files written)")`: true,
	},
}

func TestB108_AdvisoryWritesDiscardExplicitlyWithRationale(t *testing.T) {
	for _, site := range advisorySites {
		writes := advisoryWrites(t, findProdDeclaration(t, site.fn).src, site.fn)
		count, problems := advisoryPolicyProblems(writes, site)
		if count != 1 {
			t.Errorf("%s %q: expected one matching write, found %d", site.fn, site.marker, count)
		}
		for _, problem := range problems {
			t.Errorf("%s: %s", site.fn, problem)
		}
	}
}

// Restore each bare call and drop each rationale independently.
func TestB108_AdvisoryGuardCounterfactuals(t *testing.T) {
	for _, site := range advisorySites {
		t.Run(site.fn+"/"+site.marker, func(t *testing.T) {
			src := string(findProdDeclaration(t, site.fn).src)
			writes := advisoryWrites(t, []byte(src), site.fn)
			for _, w := range writes {
				if strings.Contains(w.text, site.marker) {
					checkAdvisoryMutations(t, src, site, w)
					return
				}
			}
			t.Fatal("could not find the write to mutate")
		})
	}
}

func checkAdvisoryMutations(t *testing.T, src string, site advisorySite, w advisoryWrite) {
	t.Helper()
	count, problems := advisoryPolicyProblems(advisoryWrites(t, []byte(src), site.fn), site)
	if count != 1 || len(problems) != 0 {
		t.Fatalf("guard on original: matching %d, problems %v", count, problems)
	}
	mutations := []string{
		strings.Replace(src, w.line, w.text, 1),
		strings.Replace(src, w.rationale, "", 1),
		strings.Replace(src, w.line, w.line+"\n\tfmt.Fprintln(os.Stderr, \"introduced sibling advisory\")", 1),
	}
	for i, mutated := range mutations {
		count, problems := advisoryPolicyProblems(advisoryWrites(t, []byte(mutated), site.fn), site)
		if count != 1 || len(problems) == 0 {
			t.Errorf("mutation %d: matching %d, problems %v", i+1, count, problems)
		}
	}
}
func TestB108AdvisoryGuardRejectsNeutralAdminStdoutDiagnostic(t *testing.T) {
	for _, fn := range []string{"runSharkInstallData", "runSharkUpgrade"} {
		t.Run(fn, func(t *testing.T) {
			src := "package commands\n" + readProdDeclaration(t, fn)
			for _, site := range advisorySites {
				if site.fn == fn {
					checkNeutralAdminDiagnostic(t, src, site)
					return
				}
			}
			t.Fatalf("no advisory site for %s", fn)
		})
	}
}

func checkNeutralAdminDiagnostic(t *testing.T, src string, site advisorySite) {
	t.Helper()
	closingBrace := strings.LastIndex(src, "}")
	mutant := src[:closingBrace] + "\nfmt.Println(\"Overrides unavailable\")\n" + src[closingBrace:]
	count, problems := advisoryPolicyProblems(advisoryWrites(t, []byte(mutant), site.fn), site)
	if count != 1 || len(problems) != 1 || !strings.Contains(problems[0], "Overrides unavailable") {
		t.Fatalf("neutral stdout diagnostic escaped the guard: matching %d, problems %v", count, problems)
	}
	for render := range adminResultWrites[site.fn] {
		duplicate := src[:closingBrace] + "\n" + render + "\n" + src[closingBrace:]
		count, problems = advisoryPolicyProblems(advisoryWrites(t, []byte(duplicate), site.fn), site)
		if count != 1 || len(problems) == 0 || !strings.Contains(problems[0], render) {
			t.Fatalf("identical second render escaped the guard: matching %d, problems %v", count, problems)
		}
		return
	}
	t.Fatalf("no admin render site for %s", site.fn)
}
