package viewer_test

import (
	"io/fs"
	"strings"
	"sync"
	"testing"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

// cssFilesInMacroOrder lists all embedded CSS files in original viewer.html order.
var cssFilesInMacroOrder = []string{
	"01-base-layout.css",
	"02-sprint.css",
	"03-sidebar-badges.css",
	"04-dashboard-charts.css",
	"05-entity-overview.css",
	"06-markdown-history.css",
}

// jsFilesInMacroOrder lists all embedded ES modules in original viewer.html
// top-to-bottom macro order for compatibility with legacy substring tests.
var jsFilesInMacroOrder = []string{
	"utils.js",
	"api-core.js",
	"api-mutations.js",
	"loader.js",
	"state.js",
	"app.js",
	"dashboard-core.js",
	"dashboard-charts.js",
	"entity-properties.js",
	"entity-mutation-forms.js",
	"entity-mutation-actions.js",
	"markdown-mermaid.js",
	"markdown-edit.js",
	"overview-data.js",
	"overview-pane.js",
	"sprint-data.js",
	"sprint-plan-report.js",
	"sprint-overview.js",
	"sprint-mode.js",
	"entity-view.js",
	"doc-folder-views.js",
	"sidebar-nodes.js",
	"sidebar.js",
}

var (
	combinedAssetsOnce sync.Once
	combinedAssetsText string
)

// CombinedAssetsForTest concatenates CSS -> HTML -> JS in macro order with a
// trailing function sentinel so legacy viewer.html tests keep inspecting the
// complete SPA surface without coupling to file boundaries.
func CombinedAssetsForTest() string {
	combinedAssetsOnce.Do(func() {
		var b strings.Builder
		for _, name := range cssFilesInMacroOrder {
			data, err := fs.ReadFile(viewer.CSSFS, "assets/css/"+name)
			if err != nil {
				panic("read embedded CSS " + name + ": " + err.Error())
			}
			b.Write(data)
			b.WriteByte('\n')
		}
		b.Write(viewer.ViewerHTML)
		b.WriteByte('\n')
		for _, name := range jsFilesInMacroOrder {
			data, err := fs.ReadFile(viewer.JSFS, "assets/js/"+name)
			if err != nil {
				panic("read embedded JS " + name + ": " + err.Error())
			}
			b.Write(data)
			b.WriteByte('\n')
		}
		b.WriteString("\nfunction __eof__() {}\n")
		combinedAssetsText = b.String()
	})
	return combinedAssetsText
}

func viewerHTMLContent() string {
	return CombinedAssetsForTest()
}

func requireViewerHTMLMarkers(t *testing.T, content string, label string, markers ...string) {
	t.Helper()
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("%s missing marker: %q", label, marker)
		}
	}
}

type jsScanState struct {
	depth        int
	quote        byte
	lineComment  bool
	blockComment bool
	escaped      bool
}

func (s *jsScanState) step(content string, i int) (int, bool) {
	ch := content[i]
	if s.lineComment {
		if ch == '\n' {
			s.lineComment = false
		}
		return i, false
	}
	if s.blockComment {
		if ch == '*' && i+1 < len(content) && content[i+1] == '/' {
			s.blockComment = false
			return i + 1, false
		}
		return i, false
	}
	if s.quote != 0 {
		s.stepQuote(ch)
		return i, false
	}
	return s.stepCode(content, i, ch)
}

func (s *jsScanState) stepQuote(ch byte) {
	if s.escaped {
		s.escaped = false
		return
	}
	if ch == '\\' {
		s.escaped = true
		return
	}
	if ch == s.quote {
		s.quote = 0
	}
}

func (s *jsScanState) stepCode(content string, i int, ch byte) (int, bool) {
	if ch == '/' && i+1 < len(content) {
		if content[i+1] == '/' {
			s.lineComment = true
			return i + 1, false
		}
		if content[i+1] == '*' {
			s.blockComment = true
			return i + 1, false
		}
	}
	switch ch {
	case '\'', '"', '`':
		s.quote = ch
	case '{':
		s.depth++
	case '}':
		s.depth--
		return i, s.depth == 0
	}
	return i, false
}

func extractJSFunction(t *testing.T, content string, signature string) string {
	t.Helper()
	start := strings.Index(content, signature)
	if start < 0 {
		start = strings.Index(content, "export "+signature)
		if start >= 0 {
			start += len("export ")
		}
	}
	if start < 0 {
		t.Fatalf("viewer.html missing function signature: %q", signature)
	}
	bodyStart := strings.Index(content[start:], "{")
	if bodyStart < 0 {
		t.Fatalf("viewer.html missing function body for signature: %q", signature)
	}
	var st jsScanState
	for i := start + bodyStart; i < len(content); i++ {
		next, done := st.step(content, i)
		if done {
			return content[start : next+1]
		}
		i = next
	}
	t.Fatalf("viewer.html function %q did not terminate", signature)
	return ""
}
