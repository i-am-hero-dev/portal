//go:build integration

package mcpserver_test

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-82: get_task lists the task's files, attachment_download_url gives
// a one-time link (second use 410) plus inline text; a Home task's file is
// refused to a Work-only token.
func TestAttachments_AgentListsAndDownloads(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	work, err := f.tasks.GetByKey(f.owner, f.workKey)
	require.NoError(t, err)
	file, err := f.attach.Add(f.owner, work.ID, "brief.md", []byte("# brief\nship it"))
	require.NoError(t, err)

	text, isErr := f.call(t, "get_task", map[string]any{"task_key": f.workKey})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"attachments":[{`)
	assert.Contains(t, text, `"id":"`+file.ID.Hex()+`"`)
	assert.Contains(t, text, `"name":"brief.md"`)

	text, isErr = f.call(t, "attachment_download_url", map[string]any{"attachment_id": file.ID.Hex()})
	require.False(t, isErr, text)
	var out struct {
		DownloadURL string `json:"download_url"`
		Content     string `json:"content"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	assert.Equal(t, "# brief\nship it", out.Content)
	path := out.DownloadURL[len("http://hub.test"):]

	resp, err := f.app.Test(httptest.NewRequest("GET", path, nil))
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "# brief\nship it", string(body))
	assert.Contains(t, resp.Header.Get("Content-Disposition"), `attachment; filename="brief.md"`)

	assert.Equal(t, 410, f.http(t, "GET", path, nil, ""), "second use")
	assert.Equal(t, 404, f.http(t, "GET", "/downloads/not-a-token", nil, ""))

	home, err := f.tasks.GetByKey(f.owner, f.homeKey)
	require.NoError(t, err)
	homeFile, err := f.attach.Add(f.owner, home.ID, "secret.md", []byte("# home"))
	require.NoError(t, err)
	text, isErr = f.call(t, "attachment_download_url", map[string]any{"attachment_id": homeFile.ID.Hex()})
	assert.True(t, isErr, "a Home file must be refused: %s", text)
	assert.NotContains(t, text, "/downloads/")
}
