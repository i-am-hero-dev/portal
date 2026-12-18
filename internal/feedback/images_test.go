package feedback

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

// HERO-134: a web report keeps its page and pasted screenshots; only raster
// images, within limits; another account cannot fetch them, a developer can.
func TestService_WebReportWithScreenshots(t *testing.T) {
	svc := New(testSession(t))
	require.NoError(t, svc.EnsureIndexes(context.Background()))
	ctx := agentCtx("tenant-img")

	it, err := svc.Send(ctx, Input{Kind: "idea", Title: "inbox edit", Page: "/inbox?x=1"})
	require.NoError(t, err)
	assert.Equal(t, "/inbox?x=1", it.Page)

	require.Error(t, svc.AddImages(ctx, it, [][]byte{[]byte("<svg onload=alert(1)>")}), "not a raster image")
	require.Error(t, svc.AddImages(ctx, it, [][]byte{pngHeader, pngHeader, pngHeader, pngHeader}), "too many")
	require.Error(t, svc.AddImages(ctx, it, [][]byte{append(bytes.Clone(pngHeader), make([]byte, MaxImageBytes)...)}), "too big")
	require.NoError(t, svc.AddImages(ctx, it, [][]byte{pngHeader}))

	list, err := svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Len(t, list[0].Images, 1)
	id := list[0].Images[0].ID.Hex()

	ct, data, err := svc.Image(ctx, id, false)
	require.NoError(t, err)
	assert.Equal(t, "image/png", ct)
	assert.Equal(t, pngHeader, data)
	_, _, err = svc.Image(agentCtx("someone-else"), id, false)
	require.ErrorIs(t, err, ErrImageNotFound, "another account")
	_, _, err = svc.Image(agentCtx("someone-else"), id, true)
	require.NoError(t, err, "a developer reads every account's reports")
}

func TestCleanPage(t *testing.T) {
	for in, want := range map[string]string{
		"/tasks/abc": "/tasks/abc", "https://evil.test": "", "//evil.test": "", "javascript:alert(1)": "",
		"/a\nb": "", "": "",
	} {
		assert.Equal(t, want, cleanPage(in), in)
	}
}

func TestSplitText(t *testing.T) {
	title, body := splitText("  Inbox edit\nmore words\n")
	assert.Equal(t, "Inbox edit", title)
	assert.Equal(t, "more words", body)
	long := string(bytes.Repeat([]byte("a"), 300))
	title, body = splitText(long)
	assert.Len(t, []rune(title), 200)
	assert.Equal(t, long, body)
}
