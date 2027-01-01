package service_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/tenant"
)

func TestReport_TheFilesOfAReview(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	say := func(number int64, files ...string) error {
		_, err := n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), &runner.Report{Number: number, State: model.RunPreparing, KeeperSession: true, ReviewFiles: files})
		return err
	}
	reviews := &service.CommitReviews{Runs: n.book.store}
	known := func() []string {
		t.Helper()
		files, err := reviews.ChangedFiles(tenant.Set(n.ctx, "alice"), n.run.ID)
		require.NoError(t, err)
		return files
	}
	require.NoError(t, say(1, "a.go"))
	assert.Nil(t, n.stored().CommitReview, "a run that reviews nothing gets no review by it")
	assert.Nil(t, known())

	n.book.row(n.run.ID).CommitReview = &model.CommitReview{ReviewID: bson.NewObjectID(), SHA: "a1b2c3d4"}
	assert.Nil(t, known(), "an older runner does not say")
	require.NoError(t, say(2, "a.go", "docs/b c.md"))
	require.NoError(t, say(3))
	assert.Equal(t, []string{"a.go", "docs/b c.md"}, known(), "a heartbeat takes nothing away")
	assert.Equal(t, "a1b2c3d4", n.stored().CommitReview.SHA)
	require.ErrorIs(t, say(4, slices.Repeat([]string{"a.go"}, model.MaxReviewFiles+1)...), runner.ErrBadRunReport)
	require.ErrorIs(t, say(5, ""), runner.ErrBadRunReport)

	require.NoError(t, say(6, make([]string, 0)...))
	assert.Empty(t, known(), "a second try of the run could not tell them")
	require.NoError(t, say(7, "a.go"))

	files, err := reviews.ChangedFiles(tenant.Set(n.ctx, "bob"), n.run.ID)
	require.NoError(t, err)
	assert.Nil(t, files, "the run of somebody else")
}
