package automerge

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Ready is newWorld for the tests outside the package: they use the real client
// of GitHub, which imports this package.
type Ready struct {
	Act      *Activity
	In       Input
	Task     *taskmodel.Task
	Comments func() []string
	w        *world
	recs     *records
	writes   []*mock.Call
}

func ReadyPR(t *testing.T) *Ready {
	t.Helper()
	w := newWorld(t, taskmodel.StatusInProgress)
	return &Ready{Act: w.act, In: w.in, Task: w.tasks.task, w: w, recs: w.recs, Comments: func() []string { return w.tasks.comments }}
}

// Reserves is world.reserves.
func (r *Ready) Reserves(steps ...string) { r.w.reserves(steps...) }

// OnlyWrites, called before the first Write, takes away the expectation that any write is
// stored: one that no Write expects fails the test.
func (r *Ready) OnlyWrites() {
	calls := &r.recs.store.ExpectedCalls
	*calls = slices.DeleteFunc(*calls, func(c *mock.Call) bool { return c.Method == "Save" })
}

// Write expects one write, after those that were expected before it. then says whether it is
// stored, and what the writer is told.
func (r *Ready) Write(as func(*model.Delivery) bool, then func() (stored bool, err error)) {
	r.writes = append(r.writes, r.recs.store.EXPECT().Save(ofTenant("u1"), r.recs.written(as)).RunAndReturn(func(ctx context.Context, d *model.Delivery) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		assert.Equal(r.recs.t, r.recs.rec.Version, d.Version, "changed from what was read last")
		sent := *d
		stored, err := then()
		if stored {
			r.recs.keep(&sent)
		}
		if err == nil {
			d.Version++
		}
		return err
	}).Once())
	if len(r.writes) > 1 {
		mock.InOrder(r.writes[len(r.writes)-2:]...)
	}
}

// Stored is the record as the next read finds it.
func (r *Ready) Stored() *model.Delivery {
	r.recs.t.Helper()
	return copyOf(r.recs.t, r.recs.rec)
}
