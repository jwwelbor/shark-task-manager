package contracts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC003CapturedDuplicateFindingMembersEarnNoCredit(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"angle", "decision"} {
		for _, order := range []string{"wide-first", "empty-first", "alias", "single"} {
			t.Run(kind+"/"+order, func(t *testing.T) {
				x := tc004NewLifecycle(t)
				provider := tc003DuplicateProvider(kind, order)
				require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
				dir, _ := tc003RunDisposableReview(t, x)
				_, exists, err := gaterun.ReadReviewCoverage(dir)
				require.NoError(t, err)
				require.Equal(t, order == "single", exists, "ambiguous raw finding scope must never fund a receipt")
			})
		}
	}
}

func tc003DuplicateProvider(kind, order string) string {
	if order == "single" {
		return strings.ReplaceAll(tc004Provider, "'related_files':['impact.go']", "'related_files':[]")
	}
	insertions := map[string]string{
		"wide-first":  `b'"related_files":["impact.go"],"related_files":[]'`,
		"empty-first": `b'"related_files":[],"related_files":["impact.go"]'`,
		"alias":       `b'"related_files":[],"RELATED_FILES":["impact.go"]'`,
	}
	target, other := "angle", "decision"
	if kind == "decision" {
		target, other = other, target
	}
	patch := fmt.Sprintf("%s=%s.replace(b'\"related_files\":[\"impact.go\"]', %s, 1)\n", target, target, insertions[order])
	if order == "wide-first" {
		patch += fmt.Sprintf("%s=%s.replace(b'\"related_files\":[\"impact.go\"]', b'\"related_files\":[]', 1)\n", other, other)
	}
	return strings.Replace(tc004Provider, "hash=lambda data:", patch+"hash=lambda data:", 1)
}
