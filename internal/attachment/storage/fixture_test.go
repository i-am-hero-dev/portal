//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// testSession is the database of the test; asked again with the same t it is the same one.
func testSession(t testing.TB) *mg.Session {
	t.Helper()
	return dockermongo.SharedSession(t, "test_attachment")
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func ctxFor(tid string) context.Context {
	return actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "bot"})
}

func newSvc(t *testing.T) *attachment.Service {
	t.Helper()
	s := attachment.New(testSession(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	require.NoError(t, s.EnsureLinkIndexes(context.Background()))
	return s
}
