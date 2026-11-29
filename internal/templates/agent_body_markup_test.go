package templates

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type markupScanCase struct {
	name  string
	input string
	want  []string
}

// B090 A1: ordinary markup is not an unfilled slot.
var ordinaryMarkupCases = []markupScanCase{
	{name: "br in table cell", input: "| a | a<br>b |"},
	{name: "hr", input: "above<hr>below"},
	{name: "wbr", input: "long<wbr>word"},
	{name: "paired paragraph", input: "<p>x</p>"},
	{name: "nested details", input: "<details><summary>x</summary>y</details>"},
	{name: "paired tag with attributes", input: `<label for="a">x</label>`},
	{name: "nested same name pairs", input: "<div><div>x</div></div>"},
	{name: "paired name with digit", input: "<h2>x</h2>"},
	{name: "paired name with dash", input: "<my-tag>x</my-tag>"},
	{name: "paired name with underscore", input: "<my_tag>x</my_tag>"},
	{name: "attributed pair inside a pair", input: `<div><span class="a">x</span></div>`},
	{name: "paired name starting with the last letter", input: "<z>x</z>"},
}

// B090 A2: markup removal must not hide a genuine placeholder.
var genuineBesideMarkupCases = []markupScanCase{
	{name: "beside void tag", input: "<br> <task_id>", want: []string{"<task_id>"}},
	{name: "between paired tags", input: "<details><task_id></details>", want: []string{"<task_id>"}},
	{name: "closing tag takes the latest opening", input: "<title> then <title>x</title>", want: []string{"<title>"}},
	{name: "closing tag ignores a later opening", input: "</task_id> <task_id>", want: []string{"<task_id>"}},
	{name: "attributed opening is paired", input: `<label> <label for="a">x</label>`, want: []string{"<label>"}},
	{name: "inline code closing tag pairs nothing", input: "<task_id> `</task_id>`", want: []string{"<task_id>"}},
	{name: "fenced closing tag pairs nothing", input: "<task_id>\n```\n</task_id>\n```\n", want: []string{"<task_id>"}},
	{name: "token in attribute position", input: `<a href="<url>">x</a>`, want: []string{"<url>"}},
	{name: "closing tag needs its opening bracket", input: "<task_id> /task_id>", want: []string{"<task_id>"}},
	{name: "unterminated closing tag pairs nothing", input: "<task_id> </task_id", want: []string{"<task_id>"}},
	{name: "space before the final bracket closes nothing", input: "<task_id> </task_id >", want: []string{"<task_id>"}},
	{name: "space after the slash closes nothing", input: "<task_id> </ task_id>", want: []string{"<task_id>"}},
	{name: "repeated slash closes nothing", input: "<task_id> <//task_id>", want: []string{"<task_id>"}},
}

// B090 A3: shapes whose result the repair keeps, plus the removal boundary.
var preservedScanCases = []markupScanCase{
	{name: "lone openings", input: "<a><b><c>", want: []string{"<a>", "<b>", "<c>"}},
	{name: "lone p and summary", input: "<p> and <summary>", want: []string{"<p>", "<summary>"}},
	{name: "self closing br", input: "<br/> and <br />"},
	{name: "removed tag does not join its neighbours", input: "<ta<br>sk>"},
}

func TestUnrenderedTokensB090Markup(t *testing.T) {
	groups := map[string][]markupScanCase{
		"A1": ordinaryMarkupCases,
		"A2": genuineBesideMarkupCases,
		"A3": preservedScanCases,
	}
	for id, cases := range groups {
		for _, tc := range cases {
			t.Run(id+"/"+tc.name, func(t *testing.T) {
				assert.ElementsMatch(t, tc.want, UnrenderedTokens(tc.input))
			})
		}
	}
}

// B090 A4: the hard agent-body guard shares the soft warning's definition.
func TestRenderAndLintAgentBodyB090Markup(t *testing.T) {
	vars := map[string]string{"id": "B090"}

	t.Run("accepts ordinary markup unchanged", func(t *testing.T) {
		body := "Cell a<br>b and <p>x</p>"
		got, err := RenderAndLintAgentBody(body, "developer", vars)
		require.NoError(t, err)
		assert.Equal(t, body, got)
	})

	t.Run("rejects a genuine token beside markup", func(t *testing.T) {
		_, err := RenderAndLintAgentBody("a<br>b <p>x</p> <task_id>", "developer", vars)
		var tokenErr *UnrenderedTokenError
		require.True(t, errors.As(err, &tokenErr), "got %v", err)
		assert.Equal(t, "<task_id>", tokenErr.Token)
	})
}
