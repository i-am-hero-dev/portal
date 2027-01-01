package handlers_test

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// When the new version of a file cannot be stored, the run does not list it. That
// the file of the earlier run stays on the task is tested in attachment.
func TestDirectClient_FailedStoreListsNothing(t *testing.T) {
	d := newDirectRig(t)
	r, ctx := d.lease()
	require.NoError(t, d.client.AttachFile(ctx, r.ID.Hex(), "review.md", []byte("# first")))
	d.finish(t, ctx, r)
	r, ctx = d.lease()
	d.desk.refuse["review.md"] = io.ErrUnexpectedEOF // the store is down
	require.Error(t, d.client.AttachFile(ctx, r.ID.Hex(), "review.md", []byte("# second one")))
	require.Empty(t, d.run(r.ID).Files, "the second run attached nothing")
}
