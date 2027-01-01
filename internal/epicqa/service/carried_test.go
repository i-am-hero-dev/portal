package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A record that waits holds the next round back, so a key with nothing to do gets none.
func TestFinish_OnlyKeysWithWorkAreQueued(t *testing.T) {
	const key = "DEMO-1/defect/S1/empty-title-accepted"
	for name, c := range map[string]struct {
		kind, subtask string // subtask: the status of the filed task, "" when it is gone
		filed, queued bool
	}{
		"no destination":         {kind: model.KindDefect, queued: true},
		"gap without a question": {kind: model.KindGap, queued: true},
		"asked gap":              {kind: model.KindGap, filed: true},
		"open subtask":           {kind: model.KindDefect, subtask: taskmodel.StatusTodo, filed: true},
		"cancelled subtask":      {kind: model.KindDefect, subtask: taskmodel.StatusCancelled, filed: true},
		"deleted subtask":        {kind: model.KindDefect, filed: true},
		"done subtask":           {kind: model.KindDefect, subtask: taskmodel.StatusDone, filed: true, queued: true},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			id := bson.NewObjectID()
			if c.subtask != "" {
				d.subs = append(d.subs, &taskmodel.Task{ID: id, Key: "DEMO-4", Status: c.subtask})
			}
			r := d.walking()
			r.Number, r.After = 2, 1
			r.Open = []model.Finding{keyed(key, found(c.kind, "owner", "S1", "empty-title-accepted"))}
			if c.filed {
				d.records = []model.Filing{{Key: key, Kind: c.kind, State: model.FilingFiled, TaskID: &id}}
			}
			d.reads(r)
			wrote := d.ends(r, nil)
			res := walk(first)
			res.Rechecks = []model.Recheck{{Key: key, State: model.RecheckOpen, Evidence: "still 0 rows"}}

			require.NoError(t, d.results.Finish(d.ctx, r.RunID, res))
			require.Equal(t, model.StateFound, wrote.State)
			assert.Equal(t, c.queued, len(wrote.Filings()) == 1, "%v", wrote.Filings())
		})
	}
}
