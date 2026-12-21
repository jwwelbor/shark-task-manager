package viewer_test

import (
	"strings"
	"testing"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

func viewerHTMLContent() string {
	return string(viewer.ViewerHTML)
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
