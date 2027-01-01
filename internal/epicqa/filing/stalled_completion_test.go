package filing_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// The write that ends a debt stalls on each way to it: nothing is left to do, the task is
// gone, and the move never came.
func TestFile_AStalledCompletionStopsNeitherLinkNorTheCancel(t *testing.T) {
	r := newRig(t)
	r.filer.EffectLimit = 50 * time.Millisecond
	rd := r.round(model.StateFound)
	done := r.subtask("done", taskmodel.StatusTodo, 2)
	done.QAReopens = []taskmodel.QAReopen{{Round: rd.ID, Moves: 1}}
	unmoved, gone, long := r.subtask("unmoved", taskmodel.StatusTodo, 0), bson.NewObjectID(), r.now.Add(-2*time.Hour)
	waits := finding(model.KindDefect, "no-title")
	all := []string{model.EffectParent, model.EffectComment, model.EffectAudit, model.EffectEvent, model.EffectNotice}
	rd.Filings = append(rd.Filings,
		model.Filing{Key: "done", Kind: model.KindDefect, State: model.FilingFiled, TaskID: &done.ID, Owed: true, Sent: all},
		model.Filing{Key: "gone", Kind: model.KindDefect, State: model.FilingFiled, TaskID: &gone, Owed: true},
		model.Filing{Key: "unmoved", Kind: model.KindDefect, State: model.FilingFiled, TaskID: &unmoved.ID, Owed: true, At: &long},
		model.Filing{Key: waits.Key, Kind: waits.Kind, State: model.FilingPending})
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, done.ID).Return(done, nil)
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, unmoved.ID).Return(unmoved, nil)
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, gone).Return(nil, task.ErrTaskNotFound)
	r.rounds.EXPECT().Delivered(mock.Anything, rd.ID, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ bson.ObjectID, _ string) error {
			<-ctx.Done()
			return ctx.Err()
		})
	r.rounds.EXPECT().ByID(mock.Anything, rd.ID).Return(rd, nil)
	r.rounds.EXPECT().Tried(mock.Anything, rd.ID, r.now).Return(nil).Once()
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).Return(r.epic, nil)
	r.tasks.EXPECT().FindByFinding(mock.Anything, waits.Key).Return(nil, task.ErrTaskNotFound)
	r.filer.Changed = func(context.Context, *model.Round) (string, error) { return "a newer build", nil }

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := r.filer.Link(ctx, rd.ID)
	require.NoError(t, err)
	require.NoError(t, ctx.Err())

	r.rounds.EXPECT().Settle(mock.Anything, rd.ID, waits.Key, mock.Anything, r.now).Return(true, nil).Once()
	_, err = r.filer.Write(ctx, rd.ID)
	require.NoError(t, err)
	require.NoError(t, ctx.Err())
}
