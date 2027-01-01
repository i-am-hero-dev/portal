package handout_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestHands_Able(t *testing.T) {
	r, project := newRig(t), bson.NewObjectID()
	in := []eventmodel.ProjectRef{{ID: project}}
	rows := map[string]*eventmodel.SessionRow{
		"open":      {ProjectsKnown: true, Projects: in},
		"limited":   {ProjectsKnown: true, Projects: in},
		"closed":    {Session: eventmodel.Session{Closed: true}, ProjectsKnown: true, Projects: in},
		"elsewhere": {ProjectsKnown: true},
	}
	r.sessions.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*eventmodel.SessionRow, error) {
		if row := rows[id]; row != nil {
			return row, nil
		}
		return nil, agentevent.ErrSessionNotFound
	})
	r.limits.EXPECT().LimitWaits(mock.Anything).Return([]*runnermodel.Run{{SessionID: "limited"}}, nil)

	got, err := r.hands.Able(r.ctx, project, []string{"open", "limited", "closed", "elsewhere", "gone"})
	require.NoError(t, err)
	assert.Equal(t, []string{"open"}, got)
	got, err = r.hands.Able(r.ctx, project, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// Why nobody gets a task is written once for each reason of one back.
func TestHands_Say(t *testing.T) {
	away := errors.New("away")
	for name, c := range map[string]struct{ err, want error }{
		"written":           {},
		"there already":     {err: task.ErrCommentExists},
		"the store is away": {err: away, want: away},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			u := &orchestrator.UnheldBack{Task: r.task, Verdict: bson.NewObjectID()}
			r.comments.EXPECT().CreateWithID(mock.Anything, u.ReasonID("all-busy"), r.task.ID.Hex(), "No session is free", taskmodel.CommentSystem).Return(nil, c.err)
			require.ErrorIs(t, r.hands.Say(r.ctx, u, "all-busy", "No session is free"), c.want)
		})
	}
}

func TestHands_Decline(t *testing.T) {
	r := newRig(t)
	d := &orchestrator.Declined{TaskID: r.task.ID, Decline: taskmodel.Decline{Assignment: bson.NewObjectID(), Asked: 2, At: utc.Now()}}
	r.writes.EXPECT().Decline(mock.Anything, r.task.ID, &d.Decline).Return(task.ErrHandoffChanged).Once()
	require.ErrorIs(t, r.hands.Decline(r.ctx, d), orchestrator.ErrTakenMeanwhile)
	r.writes.EXPECT().Decline(mock.Anything, r.task.ID, &d.Decline).Return(nil).Once()
	require.NoError(t, r.hands.Decline(r.ctx, d))
}
