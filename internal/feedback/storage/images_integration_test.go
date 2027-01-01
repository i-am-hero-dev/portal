//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/feedback"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

// A web report keeps its page and pasted screenshots; only raster
// images, within limits; another account cannot fetch them, a developer can.
func TestService_WebReportWithScreenshots(t *testing.T) {
	svc := feedback.New(dockermongo.PackageDatabase(t))
	require.NoError(t, svc.EnsureIndexes(context.Background()))
	ctx := agentCtx(bson.NewObjectID().Hex())

	it, err := svc.Send(ctx, feedback.Input{Kind: "idea", Title: "inbox edit", Page: "/inbox?x=1"})
	require.NoError(t, err)
	assert.Equal(t, "/inbox?x=1", it.Page)

	require.Error(t, svc.AddImages(ctx, it, [][]byte{[]byte("<svg onload=alert(1)>")}), "not a raster image")
	require.Error(t, svc.AddImages(ctx, it, [][]byte{pngHeader, pngHeader, pngHeader, pngHeader}), "too many")
	require.Error(t, svc.AddImages(ctx, it, [][]byte{append(bytes.Clone(pngHeader), make([]byte, feedback.MaxImageBytes)...)}), "too big")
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
	require.ErrorIs(t, err, feedback.ErrImageNotFound, "another account")
	_, _, err = svc.Image(agentCtx("someone-else"), id, true)
	require.NoError(t, err, "a developer reads every account's reports")
}
