package viewer_test

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// auditFetchStub replaces the network and the retry delay, and logs every request.
const auditFetchStub = `
globalThis.setTimeout = (fn) => setImmediate(fn);
globalThis.fetch = async (url, init) => {
  console.log('REQUEST ' + init.body);
  if (process.env.STUB_STATUS === 'offline') throw new Error('network down');
  return new Response(process.env.STUB_BODY, { status: Number(process.env.STUB_STATUS) });
};
`

const auditInventory = "| File | Package | Version |\n|------|---------|---------|\n" +
	"| `lib.min.js` | `lib` | `1.2.3` |\n" +
	"| `lib.min.js` | `nested` | `4.5.6` |\n"

type auditCase struct {
	name     string
	vendorMD string // defaults to auditInventory
	source   string // content of lib.min.js
	extraJS  string // a second vendored file, when set
	status   string // defaults to 200
	body     string // defaults to {}
	want     string
	requests int
}

// runVendorAudit runs the real script on a scratch vendor directory with a stubbed npm API.
func runVendorAudit(t *testing.T, tc auditCase) (string, error) {
	t.Helper()
	nodePath, err := exec.LookPath("node")
	require.NoError(t, err, "node is required for the vendor audit test")

	dir := t.TempDir()
	stub := filepath.Join(t.TempDir(), "stub.js")
	files := map[string]string{
		filepath.Join(dir, "VENDOR.md"):  cmp.Or(tc.vendorMD, auditInventory),
		filepath.Join(dir, "lib.min.js"): tc.source,
		stub:                             auditFetchStub,
	}
	if tc.extraJS != "" {
		files[filepath.Join(dir, tc.extraJS)] = ""
	}
	for name, content := range files {
		require.NoError(t, os.WriteFile(name, []byte(content), 0o600))
	}

	script := filepath.Join("..", "..", "scripts", "audit-viewer-vendor.js")
	_, err = os.ReadFile(script) // makes Go's test cache notice changes to the script
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), nodePath, "--require", stub, script, dir)
	cmd.Env = append(os.Environ(), "STUB_STATUS="+cmp.Or(tc.status, "200"), "STUB_BODY="+cmp.Or(tc.body, "{}"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestVendorAudit_PassesOnlyAfterCheckingEveryRow(t *testing.T) {
	inventory := strings.Replace(auditInventory, "`4.5.6`", "`4.5.6-rc.1`", 1) + "| `lib.min.js` | `lib` | `1.0.0` |\n"
	out, err := runVendorAudit(t, auditCase{vendorMD: inventory})

	require.NoError(t, err, out)
	assert.Contains(t, out, `REQUEST {"lib":["1.2.3","1.0.0"],"nested":["4.5.6-rc.1"]}`, "every listed version must be sent to npm")
	assert.Contains(t, out, "No known vulnerabilities in 2 vendored packages.")
}

// Every way the audit can be unable to vouch for the vendored code must fail CI.
func TestVendorAudit_FailsClosed(t *testing.T) {
	row := func(old, replacement string) string { return strings.Replace(auditInventory, old, replacement, 1) }
	unexpected := "unexpected npm advisory response"
	cases := []auditCase{
		{name: "advisory on nested package", body: `{"nested":[{"severity":"high","title":"Bad thing","url":"https://example.test/a"}]}`, want: "nested 4.5.6: [high] Bad thing", requests: 1},
		{name: "version with v prefix", vendorMD: row("`1.2.3`", "`v1.2.3`"), want: "cannot read this VENDOR.md row"},
		{name: "version without backticks", vendorMD: row("`4.5.6`", "4.5.6"), want: "cannot read this VENDOR.md row"},
		{name: "file name typo", vendorMD: row("`lib.min.js` | `nested`", "`lib.min` | `nested`"), want: "cannot read this VENDOR.md row"},
		{name: "indented row", vendorMD: row("| `lib.min.js` | `nested` | `4.5.6`", "  | `lib.min.js` | `nested` | 4.5.6"), want: "cannot read this VENDOR.md row"},
		{name: "row without a leading pipe", vendorMD: row("| `lib.min.js` | `nested`", "`lib.min.js` | `nested`"), want: "cannot read this VENDOR.md row"},
		{name: "empty inventory", vendorMD: "# Nothing listed\n", want: "no packages found in VENDOR.md"},
		{name: "file without a row", extraJS: "other.min.js", want: "other.min.js has no row in VENDOR.md", requests: 1},
		{name: "unlisted DOMPurify", source: "/*! @license DOMPurify 3.4.2 */", want: "contains DOMPurify 3.4.2, which VENDOR.md does not list", requests: 1},
		{name: "DOMPurify version differs from the listed one", vendorMD: auditInventory + "| `lib.min.js` | `dompurify` | `3.5.2` |\n", source: "/*! @license DOMPurify 3.4.2 */", want: "contains DOMPurify 3.4.2, which VENDOR.md does not list", requests: 1},
		{name: "unlisted KaTeX", source: `"KaTeX parse error: "`, want: "contains KaTeX, which VENDOR.md does not list", requests: 1},
		{name: "npm error on every attempt", status: "503", want: "npm advisory API returned HTTP 503", requests: 3},
		{name: "network down on every attempt", status: "offline", want: "network down", requests: 3},
		{name: "reply is not JSON", body: "<html>", want: "Viewer vendor audit failed", requests: 3},
		{name: "reply is an array", body: "[]", want: unexpected, requests: 3},
		{name: "reply is a boolean", body: "true", want: unexpected, requests: 3},
		{name: "reply is null", body: "null", want: unexpected, requests: 3},
		{name: "reply holds no advisory list", body: `{"error":"try later"}`, want: unexpected, requests: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runVendorAudit(t, tc)

			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr, out)
			assert.Equal(t, 1, exitErr.ExitCode(), out)
			assert.Contains(t, out, tc.want)
			assert.NotContains(t, out, "No known vulnerabilities")
			assert.Equal(t, tc.requests, strings.Count(out, "REQUEST "), out)
		})
	}
}
