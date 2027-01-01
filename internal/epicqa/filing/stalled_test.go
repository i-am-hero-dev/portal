package filing_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// owesComment adds a filed record whose comment is all that is left to do.
func (r *rig) owesComment(rd *model.Round, issue string) *taskmodel.Task {
	f := finding(model.KindDefect, issue)
	t := r.subtask(f.Key, taskmodel.StatusTodo, 2)
	t.QAReopens = []taskmodel.QAReopen{{Round: rd.ID, Moves: 1}}
	rd.Rechecks = append(rd.Rechecks, model.Recheck{Key: f.Key, State: model.RecheckOpen, Evidence: "still 0 rows"})
	rd.Open = append(rd.Open, f)
	rd.Filings = append(rd.Filings, model.Filing{Key: f.Key, Kind: f.Kind, State: model.FilingFiled, TaskID: &t.ID, Owed: true,
		Sent: []string{model.EffectParent, model.EffectAudit, model.EffectEvent, model.EffectNotice}})
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, t.ID).Return(t, nil).Once()
	return t
}

// Many records whose effect stalls take its limit once, and leave the time to cancel.
func TestFile_StalledEffectsOfManyRecordsDoNotStopTheCancel(t *testing.T) {
	const records = 25
	r := newRig(t)
	r.filer.EffectLimit = 100 * time.Millisecond
	rd := r.round(model.StateFound)
	for i := range records {
		r.owesComment(rd, fmt.Sprintf("stalled-%d", i))
	}
	waits := finding(model.KindDefect, "no-title")
	rd.Filings = append(rd.Filings, model.Filing{Key: waits.Key, Kind: waits.Kind, State: model.FilingPending})
	lost := bson.NewObjectID() // the read of its task hangs
	rd.Filings = append(rd.Filings, model.Filing{Key: "lost", Kind: model.KindDefect, State: model.FilingFiled, TaskID: &lost, Owed: true})
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, lost).
		RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}).Once()
	r.filer.Changed = func(context.Context, *model.Round) (string, error) { return "a newer build", nil }
	r.notes.EXPECT().CreateWithID(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ bson.ObjectID, _, _, _ string) (*taskmodel.Comment, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}).Times(records)
	r.reads(rd)
	r.epicIs(r.epic)
	r.tasks.EXPECT().FindByFinding(mock.Anything, waits.Key).Return(nil, task.ErrTaskNotFound).Once()
	r.rounds.EXPECT().Settle(mock.Anything, rd.ID, waits.Key, mock.Anything, r.now).
		RunAndReturn(func(ctx context.Context, _ bson.ObjectID, _ string, f *model.Filing, _ time.Time) (bool, error) {
			assert.Equal(t, model.FilingCancelled, f.State)
			return true, ctx.Err()
		}).Once()
	r.reads(rd)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second) // one after another would need 2.5 s
	defer cancel()
	_, err := r.filer.Write(ctx, rd.ID)
	require.NoError(t, err)
	require.NoError(t, ctx.Err())
}

// What is owed is done before the looks for pending records, and a look that hangs ends at its
// limit: the replaced build then cancels the sibling.
func TestFile_AHangingLookStopsNeitherEffectsNorTheCancel(t *testing.T) {
	r := newRig(t)
	r.filer.EffectLimit = 100 * time.Millisecond
	rd := r.round(model.StateFound)
	now := r.owesComment(rd, "empty-list")
	hangs, waits := finding(model.KindDefect, "no-title"), finding(model.KindDefect, "no-price")
	rd.Filings = append(rd.Filings, model.Filing{Key: hangs.Key, Kind: hangs.Kind, State: model.FilingPending},
		model.Filing{Key: waits.Key, Kind: waits.Kind, State: model.FilingPending})
	r.filer.Changed = func(context.Context, *model.Round) (string, error) { return "a newer build", nil }
	read := r.rounds.EXPECT().ByID(mock.Anything, rd.ID).RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*model.Round, error) {
		return rd, ctx.Err()
	})
	read.Times(2)
	r.rounds.EXPECT().Tried(mock.Anything, rd.ID, r.now).Return(nil).Once()
	r.epicIs(r.epic)
	r.noted(now, nil)
	noted := r.acks(rd, rd.Filings[0].Key, model.EffectComment, true)
	r.delivered(rd, rd.Filings[0].Key)
	r.tasks.EXPECT().FindByFinding(mock.Anything, waits.Key).Return(nil, task.ErrTaskNotFound)
	r.tasks.EXPECT().FindByFinding(mock.Anything, hangs.Key).
		RunAndReturn(func(ctx context.Context, _ string) (*taskmodel.Task, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}).Once().NotBefore(noted)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := r.filer.Link(ctx, rd.ID)
	require.NoError(t, err)
	require.NoError(t, ctx.Err())

	// Write: the debt is paid, the look hangs again, the sibling is cancelled.
	rd.Filings[0].Owed = false
	r.reads(rd)
	r.epicIs(r.epic)
	r.tasks.EXPECT().FindByFinding(mock.Anything, hangs.Key).
		RunAndReturn(func(ctx context.Context, _ string) (*taskmodel.Task, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}).Once()
	r.rounds.EXPECT().Settle(mock.Anything, rd.ID, waits.Key, mock.Anything, r.now).Return(true, nil)
	r.reads(rd)
	_, _ = r.filer.Write(ctx, rd.ID)
	require.NoError(t, ctx.Err())
}
