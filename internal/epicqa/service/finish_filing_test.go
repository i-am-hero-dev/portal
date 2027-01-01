package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
)

// S19: Temporal does not answer the hub: the walker has its success at once and the
// records wait for the scan.
func TestFinish_TheFilingStartDoesNotHoldTheAnswer(t *testing.T) {
	d := newDesk(t)
	release, asked := make(chan struct{}), make(chan bson.ObjectID, 1)
	d.results.File = func(ctx context.Context, tenantID string, id bson.ObjectID) error {
		assert.Equal(t, "alice", tenantID)
		asked <- id
		<-release // Temporal hangs
		return ctx.Err()
	}
	defer close(release)
	r := d.walking()
	d.reads(r)
	wrote := d.ends(r, nil)
	began := time.Now()
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first, found(model.KindDefect, "owner", "S1", "empty-title-accepted"))))
	assert.Less(t, time.Since(began), time.Second, "the answer does not wait for the start")
	assert.Equal(t, r.ID, <-asked)
	assert.Equal(t, model.StateFound, wrote.State)
	require.Len(t, wrote.Findings, 1)
}

// S6: the same result posted again, also while the worker files: a success, and nothing is
// written, so no record goes back to pending.
func TestFinish_TheSameResultPostedTwiceKeepsTheRecords(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	defect, beyond := found(model.KindDefect, "owner", "S1", "empty-title-accepted"), found(model.KindBeyond, "member", "description", "export")
	res := walk(first, defect, beyond)
	d.reads(r)
	wrote := d.ends(r, nil)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, res))
	kept := checked(r, model.StateFound, keyed("DEMO-1/defect/S1/empty-title-accepted", defect), keyed("DEMO-1/beyond/description/export", beyond))
	assert.Equal(t, kept.Findings, wrote.Findings)
	for _, state := range []string{model.FilingPending, model.FilingFiled} {
		kept.Filings = []model.Filing{{Key: kept.Findings[0].Key, Kind: model.KindDefect, State: state}, {Key: kept.Findings[1].Key, Kind: model.KindBeyond, State: model.FilingPending}}
		d.reads(kept)
		require.NoError(t, d.results.Finish(d.ctx, r.RunID, res))
	}
	d.store.AssertNumberOfCalls(t, "End", 1)
}
