package attachment

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestR2UploadURL_SignsDeclaredLength(t *testing.T) {
	blobs, err := NewR2("https://objects.example", "fixture", "fixture-key", "fixture-credential")
	require.NoError(t, err)
	raw, err := blobs.UploadURL(context.Background(), "staged/attachments/fixture", 42, 2*time.Minute)
	require.NoError(t, err)
	u, err := url.Parse(raw)
	require.NoError(t, err)
	require.Contains(t, u.Query().Get("X-Amz-SignedHeaders"), "content-length")
	require.Equal(t, "120", u.Query().Get("X-Amz-Expires"))
}
