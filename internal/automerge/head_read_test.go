package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

// A hosted back that is published between the two reads of the gate still holds the head,
// for each reader of the gate.
func TestHeadGate_APublicationBetweenTheReads(t *testing.T) {
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	for _, reader := range []string{"Approved", "Qualifies", "MergeHold"} {
		w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
		said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
		run := bson.NewObjectID()
		saved := reaction.Record{
			TaskID: w.tasks.task.ID, Repo: "alice/portal", SHA: sha1, State: reaction.StateBack, Holds: tasktier.HoldsNone, EndedAt: &at,
			Attempts: []reaction.Attempt{{RunID: run}},
			Verdict:  &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha1, DecidedAt: at},
		}
		gate := headGate(t, said, nil, w.tasks.task.ID)
		records := reactionmocks.NewSeatRecords(t)
		records.EXPECT().ByTask(mock.Anything, w.tasks.task.ID).RunAndReturn(func(context.Context, bson.ObjectID) ([]reaction.Record, error) {
			before := saved
			// Right after this read the workflow makes the comment and marks the record.
			c := said.add(taskmodel.ReviewBack, sha1, "reviewer", actor.TypeSystem)
			c.ID, c.CreatedAt, saved.SaidRun = run, at, run
			return []reaction.Record{before}, nil
		}).Once()
		gate.Records = records

		switch reader {
		case "MergeHold":
			hold, err := gate.MergeHold(t.Context(), w.tasks.task, "alice/portal", sha1, false)
			require.NoError(t, err)
			assert.Contains(t, hold.Why, "back")
		case "Qualifies":
			ok, err := gate.Qualifies(t.Context(), w.tasks.task, "alice/portal", sha1, false)
			require.NoError(t, err)
			assert.False(t, ok, reader)
		default:
			ok, err := gate.Approved(t.Context(), w.tasks.task, "alice/portal", sha1)
			require.NoError(t, err)
			assert.False(t, ok, reader)
		}
	}
}
