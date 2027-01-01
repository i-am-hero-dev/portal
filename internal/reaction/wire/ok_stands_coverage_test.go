//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// A hosted verdict is never lost to a bad key: it is dropped and the finding is filed.
func TestOKStands_ABadCoverageKeyIsDroppedAndFiled(t *testing.T) {
	const sha = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
	ctx, task := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	comments, say := talk(t)
	files, filed := filing(t)
	s := &okStands{Tasks: reviewedTask(t), Comments: comments, Deliveries: deliverymocks.NewHolders(t), FollowUps: files,
		Log: zap.NewNop(), Coverage: func(context.Context, []string) ([]*taskmodel.Task, error) { return nil, nil }}
	say(reported(sha))
	r, rv := asked(task, sha), rarely()
	r.Review = tasktier.ReviewCheck
	rv.Points[0].CoveredBy = "DEMO-404" // a rare case: it becomes a follow-up

	got := settle(t, Stands{s}, r, rv, reaction.StateOK)
	require.NoError(t, s.apply(ctx, got, got.Verdict))
	require.Len(t, *filed, 1)
	require.Len(t, got.Verdict.FollowUps, 1)
	assert.Empty(t, got.Verdict.FollowUps[0].CoveredBy)
	assert.Equal(t, "DEMO-2", got.Verdict.FollowUps[0].Destination)
}
