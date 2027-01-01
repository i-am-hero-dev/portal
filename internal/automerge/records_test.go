package automerge

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

// records is the delivery record of one task behind the mocked storage. One look writes it
// several times and reads it in between, so a read answers what the last write was given.
// A write that fails or is refused is an expectation of the test.
type records struct {
	t     *testing.T
	task  bson.ObjectID
	mu    sync.Mutex // looks may run at once
	store *deliverymocks.Storage
	rec   *model.Delivery // what the next read finds
	found func()          // runs after each read, before its answer is used
}

func newRecords(t *testing.T, store *deliverymocks.Storage, rec *model.Delivery) *records {
	t.Helper()
	r := &records{t: t, task: rec.TaskID, store: store, rec: rec}
	store.EXPECT().Find(ofTenant("u1"), rec.TaskID).RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*model.Delivery, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.found != nil {
			defer r.found() // after the lock is let go
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return copyOf(t, r.rec), nil
	}).Maybe()
	store.EXPECT().Save(ofTenant("u1"), r.written(nil)).RunAndReturn(func(ctx context.Context, d *model.Delivery) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		assert.Equal(r.t, r.rec.Version, d.Version, "changed from what was read last")
		r.keep(d)
		return nil
	}).Maybe()
	return r
}

// written matches a write of this record that is as the test says.
func (r *records) written(as func(*model.Delivery) bool) any {
	return mock.MatchedBy(func(d *model.Delivery) bool { return d.TaskID == r.task && (as == nil || as(d)) })
}

// keep has the next read find d.
func (r *records) keep(d *model.Delivery) {
	r.t.Helper()
	d.Version++
	r.rec = copyOf(r.t, d)
}

// failsNext expects a write next, which does not get through.
func (r *records) failsNext() {
	r.store.EXPECT().Save(ofTenant("u1"), r.written(nil)).Return(errors.New("save: down")).Once()
	putFirst(&r.store.Mock)
}

// refuses expects a write as the test says: then happens just before it, and somebody else
// was faster.
func (r *records) refuses(as func(*model.Delivery) bool, then func()) {
	r.store.EXPECT().Save(ofTenant("u1"), r.written(as)).RunAndReturn(func(context.Context, *model.Delivery) error {
		then()
		return delivery.ErrStale
	}).Once()
	putFirst(&r.store.Mock)
}

// changed says that somebody else saved the record. A look that read it before writes the
// version that changed returns: the test says whether that write comes, with stale.
func (r *records) changed() (before int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	before = r.rec.Version
	r.rec.Version++
	return before
}

// stale expects one write of what was read at this version, which is refused.
func (r *records) stale(version int64) {
	at := func(d *model.Delivery) bool { return d.Version == version }
	r.store.EXPECT().Save(ofTenant("u1"), r.written(at)).Return(delivery.ErrStale).Once()
	putFirst(&r.store.Mock)
}

// version is the one of the record as the next read finds it.
func (r *records) version() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rec.Version
}

// noOtherRecords answers the searches for the squash commit: no record of another task has it.
func noOtherRecords(store *deliverymocks.Storage) {
	store.EXPECT().WithMerge(ofTenant("u1"), squashSHA).Return(nil, nil).Maybe()
	store.EXPECT().WithCommits(ofTenant("u1"), []string{squashSHA}).Return(nil, nil).Maybe()
	store.EXPECT().WithPR(mock.Anything, mock.Anything, 7).Return(nil, nil).Maybe()
}

// putFirst has the newest expectation answer before the older ones. A test calls it while
// no look is inside the mock.
func putFirst(m *mock.Mock) {
	last := len(m.ExpectedCalls) - 1
	m.ExpectedCalls = slices.Insert(m.ExpectedCalls[:last:last], 0, m.ExpectedCalls[last])
}

// ofTenant matches the context of a tenant.
func ofTenant(id string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == id })
}

// copyOf is the record as the database gives it back: it shares nothing with d.
func copyOf(t *testing.T, d *model.Delivery) *model.Delivery {
	t.Helper()
	raw, err := bson.Marshal(d)
	require.NoError(t, err)
	var out model.Delivery
	require.NoError(t, bson.Unmarshal(raw, &out))
	return &out
}
