package commands

import (
	"strings"
	"testing"
)

// A sole, otherwise legitimate human render must not be exempt when it moves
// ahead of the JSON return and can contaminate machine-readable stdout.
func TestB108AdvisoryGuardRejectsRelocatedHumanRender(t *testing.T) {
	const render = `fmt.Printf("Extracted content bundle to %s\n", dest)`
	src := string(findProdDeclaration(t, "runSharkInstallData").src)
	if strings.Count(src, render) != 1 {
		t.Fatal("expected exactly one human render")
	}
	mutant := strings.Replace(src, render, "", 1)
	start := strings.Index(mutant, "func runSharkInstallData(")
	if start < 0 {
		t.Fatal("missing install handler")
	}
	open := start + strings.Index(mutant[start:], "{")
	mutant = mutant[:open+1] + "\n" + render + "\n" + mutant[open+1:]
	for _, site := range advisorySites {
		if site.fn == "runSharkInstallData" {
			_, problems := advisoryPolicyProblems(advisoryWrites(t, []byte(mutant), site.fn), site)
			if len(problems) == 0 {
				t.Fatal("guard accepted a human render before JSON handling")
			}
			return
		}
	}
	t.Fatal("missing install advisory site")
}

func TestB108AdvisoryGuardChecksEveryAdminRender(t *testing.T) {
	for fn, renders := range adminResultWrites {
		src := string(findProdDeclaration(t, fn).src)
		for render := range renders {
			t.Run(fn+"/"+render, func(t *testing.T) {
				if strings.Count(src, render) != 1 {
					t.Fatalf("expected one render: %s", render)
				}
				mutant := strings.Replace(src, render, "", 1)
				start := strings.Index(mutant, "func "+fn+"(")
				if start < 0 {
					t.Fatal("missing handler")
				}
				open := start + strings.Index(mutant[start:], "{")
				mutant = mutant[:open+1] + "\n" + render + "\n" + mutant[open+1:]
				assertJSONWriteRejected(t, fn, mutant)
			})
		}
	}
}

func TestB108AdvisoryGuardRejectsJSONHelperAndDiscardedStdout(t *testing.T) {
	for _, fn := range []string{"runSharkInstallData", "runSharkUpgrade"} {
		src := string(findProdDeclaration(t, fn).src)
		start := strings.Index(src, "func "+fn+"(")
		open := start + strings.Index(src[start:], "{")
		for name, statement := range map[string]string{
			"helper":           "printConfigUpdateMessage(false, \"\", \"\")",
			"discarded stdout": "// Advisory: deliberately discard the write error.\n_, _ = fmt.Fprintln(os.Stdout, \"safe-looking diagnostic\")",
			"deferred stdout":  "defer fmt.Println(\"deferred diagnostic\")",
			"goroutine stdout": "go fmt.Println(\"concurrent diagnostic\")",
		} {
			t.Run(fn+"/"+name, func(t *testing.T) {
				mutant := src[:open+1] + "\n" + statement + "\n" + src[open+1:]
				assertJSONWriteRejected(t, fn, mutant)
			})
		}
	}
}

func TestB108AdvisoryGuardRejectsHelperOutsideAdmin(t *testing.T) {
	const fn = "addSingleSprintEntity"
	src := string(findProdDeclaration(t, fn).src)
	start := strings.Index(src, "func "+fn+"(")
	open := start + strings.Index(src[start:], "{")
	mutant := src[:open+1] + "\nprintConfigUpdateMessage(true, \"\", \"\")\n" + src[open+1:]
	for _, site := range advisorySites {
		if site.fn == fn {
			_, problems := advisoryPolicyProblems(advisoryWrites(t, []byte(mutant), fn), site)
			for _, problem := range problems {
				if strings.Contains(problem, "unapproved stdout helper") {
					return
				}
			}
			t.Fatalf("helper escaped guard: %v", problems)
		}
	}
	t.Fatal("missing sprint advisory site")
}

func assertJSONWriteRejected(t *testing.T, fn, source string) {
	t.Helper()
	for _, site := range advisorySites {
		if site.fn == fn {
			_, problems := advisoryPolicyProblems(advisoryWrites(t, []byte(source), fn), site)
			for _, problem := range problems {
				if strings.Contains(problem, "stdout write reachable in JSON mode") {
					return
				}
			}
			t.Fatalf("JSON-reachable write not rejected: %v", problems)
		}
	}
	t.Fatalf("missing advisory site for %s", fn)
}
