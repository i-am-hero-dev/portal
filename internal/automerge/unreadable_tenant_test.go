package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
)

// ReportUnreadable has no HTTP session either: an input with no tenant is
// refused before the task, the record or the tier service is touched, with an
// error Temporal does not retry and no panic.
func TestReportUnreadable_NoTenantIsRefusedBeforeStorage(t *testing.T) {
	w, ft := tierWorld(t, "a.go")
	in := w.in
	in.TenantID = ""
	require.NotPanics(t, func() {
		err := w.act.ReportUnreadable(context.Background(), in, "list files: 502")
		require.Error(t, err)
		var app *temporal.ApplicationError
		require.ErrorAs(t, err, &app)
		assert.True(t, app.NonRetryable())
	})
	assert.Empty(t, w.tasks.comments)
	assert.Empty(t, ft.diffs, "the tier service was not asked")
}
