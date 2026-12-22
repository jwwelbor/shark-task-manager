package sharkdata

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEmbedded_FeatureTemplateRelativeLinks(t *testing.T) {
	content := readEmbeddedString(t, "file_templates/feature.md")
	assert.Contains(t, content, "(../epic.md)")
	assert.Contains(t, content, "(../architecture.md)")
	assert.NotContains(t, content, "(../../epic.md)")
	assert.NotContains(t, content, "(../../architecture.md)")
}
