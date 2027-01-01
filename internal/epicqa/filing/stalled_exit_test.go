package filing_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The real publisher drops the deadline of its caller.
func TestFile_APublishThatIgnoresItsLimitIsLeft(t *testing.T) {
	r := newRig(t)
	r.filer.EffectLimit = 50 * time.Millisecond
	rd := r.round(model.StateFound)
	moved := r.subtask("done", taskmodel.StatusTodo, 2)
	moved.QAReopens = []taskmodel.QAReopen{{Round: rd.ID, Moves: 1}}
	rd.Filings = []model.Filing{{Key: "done", Kind: model.KindDefect, State: model.FilingFiled, TaskID: &moved.ID, Owed: true,
		Sent: []string{model.EffectParent, model.EffectComment, model.EffectAudit, model.EffectNotice}}}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	r.taskIs(moved)
	r.tasks.EXPECT().PublishQAReopen(mock.Anything, moved).
		RunAndReturn(func(context.Context, *taskmodel.Task) error {
			<-release
			return errors.New("redis is gone")
		}).Once()
	r.reads(rd)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := r.filer.Write(ctx, rd.ID)

	require.NoError(t, err)
	require.NoError(t, ctx.Err())
}

// A step that wrote and then cannot go on still delivers what its reopens owe.
func TestFile_AFailedCheckStillDelivers(t *testing.T) {
	for name, changed := range map[string]error{"the check fails": errors.New("no answer"), "the epic is not readable": nil} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			var found []model.Finding
			for i := range filing.Batch + 1 {
				found = append(found, finding(model.KindDefect, fmt.Sprintf("issue-%d", i)))
			}
			rd := r.round(model.StateFound, found...)
			// The first write fails, so the epic is looked at again before the eleventh.
			r.tasks.EXPECT().Create(mock.Anything, r.defectInput(rd, &found[0])).Return(nil, errors.New("no write")).Once()
			r.absent(found[0].Key)
			r.writes(rd, found[1:filing.Batch]...)
			checks := 0
			r.filer.Changed = func(context.Context, *model.Round) (string, error) {
				if checks++; checks == 1 {
					return "", nil
				}
				if changed != nil {
					return "", changed
				}
				return "a newer build", nil
			}
			if changed == nil {
				r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).Return(nil, errors.New("no answer")).Once()
			}
			r.reads(rd)
			after := r.round(model.StateFound)
			owes := r.owesComment(after, "reopened")
			after.ID = rd.ID
			owes.QAReopens[0].Round = rd.ID
			r.noted(owes, nil)
			r.acks(rd, after.Filings[0].Key, model.EffectComment, true)
			r.delivered(rd, after.Filings[0].Key)
			r.reads(after)

			_, err := r.filer.Write(t.Context(), rd.ID)

			assert.Error(t, err)
		})
	}
}
