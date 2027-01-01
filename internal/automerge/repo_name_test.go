package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
)

// A repo name that is a path step is bad input for the judge and for the
// unreadable report alike: refused before the task, the record or GitHub is
// touched, and not retried.
func TestActivity_PathStepRepoNamesAreBadInput(t *testing.T) {
	for _, repo := range []string{"../x", "alice/..", ".", "..", "./x"} {
		w, ft := tierWorld(t, "a.go")
		in := w.in
		in.Repo = repo
		_, err := w.act.Run(context.Background(), in)
		require.Error(t, err, repo)
		var app *temporal.ApplicationError
		require.ErrorAs(t, err, &app, repo)
		assert.True(t, app.NonRetryable(), repo)

		err = w.act.ReportUnreadable(context.Background(), in, "502")
		require.ErrorAs(t, err, &app, repo)
		assert.True(t, app.NonRetryable(), repo)
		assert.Empty(t, w.tasks.comments, repo)
		assert.Empty(t, ft.diffs, repo)
	}
}
