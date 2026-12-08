package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

// Exactly one of task_key and project_key is required; the check runs
// before any lookup, so no services are needed.
func TestAttachmentUploadURL_NeedsExactlyOneKey(t *testing.T) {
	srv := &Server{}
	for _, in := range []UploadURLIn{{}, {TaskKey: "HERO-1", ProjectKey: "HERO"}} {
		_, _, err := srv.attachmentUploadURL(context.Background(), nil, in)
		require.Error(t, err)
		assert.Equal(t, 422, errx.HTTPStatus(err), "%+v", in)
	}
}
