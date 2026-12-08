//go:build integration

package mcpserver_test

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/attachment"
)

// HERO-310: delete_attachment removes a file of a task the token can see;
// a file of a task outside the token's areas is refused and stays.
func TestAttachments_AgentDeletes(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	work, err := f.tasks.GetByKey(f.owner, f.workKey)
	require.NoError(t, err)
	file, err := f.attach.Add(f.owner, work.ID, "wrong.pdf.md", []byte("# uploaded by mistake"))
	require.NoError(t, err)

	text, isErr := f.call(t, "delete_attachment", map[string]any{"attachment_id": file.ID.Hex()})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"deleted":"`+file.ID.Hex()+`"`)
	_, err = f.attach.Get(f.owner, file.ID.Hex())
	require.ErrorIs(t, err, attachment.ErrNotFound)

	text, isErr = f.call(t, "get_task", map[string]any{"task_key": f.workKey})
	require.False(t, isErr, text)
	assert.NotContains(t, text, file.ID.Hex())

	home, err := f.tasks.GetByKey(f.owner, f.homeKey)
	require.NoError(t, err)
	homeFile, err := f.attach.Add(f.owner, home.ID, "keep.md", []byte("# home"))
	require.NoError(t, err)
	text, isErr = f.call(t, "delete_attachment", map[string]any{"attachment_id": homeFile.ID.Hex()})
	assert.True(t, isErr, "a Home file must be refused: %s", text)
	_, err = f.attach.Get(f.owner, homeFile.ID.Hex())
	require.NoError(t, err, "the Home file must still exist")
}

// HERO-310: an HTML page is accepted but only ever downloaded — the one-time
// link answers octet-stream, attachment disposition, nosniff and a sandbox
// CSP, so the browser saves it instead of running it on our origin.
func TestAttachments_HTMLIsDownloadOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	work, err := f.tasks.GetByKey(f.owner, f.workKey)
	require.NoError(t, err)
	page := []byte("<html><script>alert(1)</script></html>")
	file, err := f.attach.Add(f.owner, work.ID, "deck.html", page)
	require.NoError(t, err)
	assert.Equal(t, "application/octet-stream", file.ContentType)

	text, isErr := f.call(t, "attachment_download_url", map[string]any{"attachment_id": file.ID.Hex()})
	require.False(t, isErr, text)
	var out struct {
		DownloadURL string `json:"download_url"`
		Content     string `json:"content"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	assert.Empty(t, out.Content, "HTML is not inlined like text")

	resp, err := f.app.Test(httptest.NewRequest("GET", out.DownloadURL[len("http://hub.test"):], nil))
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, page, body)
	assert.Equal(t, "application/octet-stream", resp.Header.Get("Content-Type"))
	assert.Contains(t, resp.Header.Get("Content-Disposition"), `attachment; filename="deck.html"`)
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "sandbox")
}
