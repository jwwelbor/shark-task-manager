package commands

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// `shark create idea` once registered --tag without binding it, so tags were
// dropped without an error, and it had no --size, so projects that require a
// size could not create ideas. Registration alone does not prove a flag works.
func TestCreateIdeaFlagsReachTheIdea(t *testing.T) {
	origTags, origSize := ideaCreateTags, ideaCreateSizeFlag
	t.Cleanup(func() { ideaCreateTags, ideaCreateSizeFlag = origTags, origSize })

	require.NoError(t, createIdeaCmd.Flags().Set("tag", "cli"))
	require.NoError(t, createIdeaCmd.Flags().Set("size", "S"))

	input, err := parseCreateIdeaInput("An idea")
	require.NoError(t, err)
	assert.Equal(t, []string{"cli"}, input.Tags)
	require.NotNil(t, input.Size)
	assert.Equal(t, 2, *input.Size)
}
