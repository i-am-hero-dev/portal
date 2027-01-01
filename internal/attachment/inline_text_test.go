package attachment

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only a small text file comes back inline: an HTML page, kept as a download, and
// a large text are not read at all.
func TestInlineText_OnlySmallTextFiles(t *testing.T) {
	for _, a := range []*Attachment{
		{Name: "deck.html", ContentType: "application/octet-stream", Size: 40},
		{Name: "big.md", ContentType: "text/markdown; charset=utf-8", Size: InlineTextLimit + 1},
	} {
		text, err := (&Service{}).InlineText(context.Background(), a)
		require.NoError(t, err, a.Name)
		assert.Empty(t, text, a.Name)
	}
}
