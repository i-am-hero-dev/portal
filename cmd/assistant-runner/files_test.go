package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/assistant/protocol"
)

func TestWriteFiles_SavesInsideTurnDirWithPlainNames(t *testing.T) {
	dir := t.TempDir()
	prompt, err := writeFiles(dir, "", []protocol.File{
		{Name: "../../etc/passwd", Data: []byte("x")},
		{Name: "скрін 1.png", Data: []byte("png")},
	})
	require.NoError(t, err)
	p1 := filepath.Join(dir, "attachments", "1-passwd")
	p2 := filepath.Join(dir, "attachments", "2-1.png")
	assert.Contains(t, prompt, "Look at the attached files.")
	assert.Contains(t, prompt, p1)
	assert.Contains(t, prompt, p2)
	got, err := os.ReadFile(p2)
	require.NoError(t, err)
	assert.Equal(t, "png", string(got))

	same, err := writeFiles(t.TempDir(), "hi", nil)
	require.NoError(t, err)
	assert.Equal(t, "hi", same)
}
