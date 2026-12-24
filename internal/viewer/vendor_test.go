package viewer_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

var expectedVendorFiles = []string{
	"marked.min.js",
	"purify.min.js",
	"mermaid.min.js",
	"svg-pan-zoom.min.js",
}

func TestViewerHTMLNoExternalCDNSecurityContract(t *testing.T) {
	content := viewerHTMLContent()
	shell := string(viewer.ViewerHTML)

	assert.NotContains(t, content, "cdn.jsdelivr.net", "viewer assets must not reference external jsDelivr CDN")

	for _, name := range expectedVendorFiles {
		tag := `<script src="/assets/vendor/` + name + `"></script>`
		assert.Contains(t, shell, tag, "viewer.html shell must load vendored script %s", name)
	}
}

func TestViewerHTMLSanitizationWiring(t *testing.T) {
	content := viewerHTMLContent()
	fn := extractJSFunction(t, content, "function renderMarkdownFromString(")

	assert.Contains(t, fn, "DOMPurify.sanitize(", "marked.parse output must pass through DOMPurify.sanitize")
	assert.Contains(t, fn, "USE_PROFILES: { html: true }", "DOMPurify must use html profile to retain mermaid pre/code")
	assert.Contains(t, fn, "typeof DOMPurify", "must check DOMPurify availability and fail closed")
	assert.NotContains(t, fn, "escapeHtml(marked.parse", "must not fall back to escapeHtml on HTML output")
	assert.NotContains(t, fn, "CDN blocked", "offline viewer must not reference CDN blocked text")
	assert.Contains(t, fn, "renderMermaidIn(mdDiv)", "mermaid post-processing must remain wired")
}

func TestVendorMetadataChecksums(t *testing.T) {
	vendorDir := filepath.Join("assets", "vendor")
	metaBytes, err := os.ReadFile(filepath.Join(vendorDir, "VENDOR.md"))
	require.NoError(t, err, "assets/vendor/VENDOR.md must exist")
	meta := string(metaBytes)

	for _, name := range expectedVendorFiles {
		t.Run(name, func(t *testing.T) {
			data, readErr := os.ReadFile(filepath.Join(vendorDir, name))
			require.NoError(t, readErr, "vendored file %s must exist", name)
			require.NotEmpty(t, data)

			sum := sha256.Sum256(data)
			hexSum := hex.EncodeToString(sum[:])
			assert.Contains(t, meta, name)
			assert.Contains(t, meta, hexSum, "VENDOR.md must record SHA-256 checksum for %s", name)
		})
	}
}

func assertVendorFSEntries(t *testing.T, vfs fs.FS) {
	t.Helper()
	for _, name := range expectedVendorFiles {
		data, err := fs.ReadFile(vfs, "assets/vendor/"+name)
		require.NoError(t, err, "VendorFS must embed %s", name)
		assert.NotEmpty(t, data)
	}
	_, err := fs.Stat(vfs, "assets/vendor/VENDOR.md")
	assert.Error(t, err, "VendorFS must not embed VENDOR.md")
}

func TestVendorFS_EmbedsOnlyJS(t *testing.T) {
	assertVendorFSEntries(t, viewer.VendorFS)
}

func TestVendorHTMLMermaidStrictSecurityLevel(t *testing.T) {
	content := viewerHTMLContent()
	fn := extractJSFunction(t, content, "function initMermaid()")
	assert.Contains(t, fn, "securityLevel: 'strict'")
}

func TestRenderMarkdownFromString_SanitizesAndFailsClosed(t *testing.T) {
	content := viewerHTMLContent()
	fn := extractJSFunction(t, content, "function renderMarkdownFromString(")
	compact := strings.ReplaceAll(fn, " ", "")
	assert.Contains(t, compact, "DOMPurify.sanitize(marked.parse(body),sanitizeOpts)", "frontmatter branch must sanitize parsed markdown body")
	assert.Contains(t, compact, "DOMPurify.sanitize(marked.parse(rawContent),sanitizeOpts)", "non-frontmatter branch must sanitize parsed markdown")
	assert.Contains(t, compact, "typeofDOMPurify==='undefined'", "must check DOMPurify availability explicitly")
	assert.Contains(t, fn, "Refusing to render Markdown content.", "fail-closed branch must refuse rendering without DOMPurify")
}

func TestViewerHTML_AllMutatingFetchesAttachCSRFToken(t *testing.T) {
	content := viewerHTMLContent()
	headerFn := extractJSFunction(t, content, "function mutationHeaders(")
	assert.Contains(t, headerFn, "getSharkCSRFToken()")
	assert.Contains(t, headerFn, "headers['X-Shark-Token'] = token")
	assert.Contains(t, headerFn, "headers['Content-Type'] = 'application/json'")

	metaFn := extractJSFunction(t, content, "function getSharkCSRFToken()")
	assert.Contains(t, metaFn, `meta[name="shark-csrf-token"]`)

	assert.GreaterOrEqual(t, strings.Count(content, "headers: mutationHeaders("), 6, "all 6 mutating fetch calls must pass headers: mutationHeaders(...)")
	for _, name := range []string{
		"function apiPatchViewerEntity(",
		"function apiTransitionViewerEntity(",
		"function apiCreateViewerNote(",
		"function apiCreateViewerRelationship(",
		"function apiDeleteViewerRelationship(",
		"function saveEdit(",
	} {
		fn := extractJSFunction(t, content, name)
		assert.Contains(t, fn, "headers: mutationHeaders(", "%s must pass CSRF headers via mutationHeaders", name)
	}
}
