package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-133: the edit form holds the text escaped and saves with PUT.
func TestInboxEditForm(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, InboxEditForm(InboxItem{ID: "abc", Content: "паркан\n<img src=x onerror=alert(1)>"}).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `hx-put="/inbox/abc"`)
	assert.Contains(t, out, "паркан\n&lt;img src=x onerror=alert(1)&gt;</textarea>")
	assert.NotContains(t, out, "<img")
	buf.Reset()
	require.NoError(t, InboxItemRow(InboxItem{ID: "abc", Content: "x"}).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), `hx-get="/inbox/abc/edit"`)
}
