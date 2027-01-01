package service_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// runBook holds runs in memory behind a mock of the run storage. What only the
// database decides (the filters, the compare-and-set) is tested in the storage
// package.
type runBook struct {
	t     *testing.T
	store *mocks.RunStorage
	rows  []*model.Run // the oldest first
	// afterRead is called once, after a Get has read its run.
	afterRead func()
}

func newRunBook(t *testing.T) *runBook {
	t.Helper()
	b := &runBook{t: t, store: mocks.NewRunStorage(t)}
	e := b.store.EXPECT()
	e.Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run) error {
		b.add(r)
		return nil
	}).Maybe()
	e.Get(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, tenantID string, id bson.ObjectID) (*model.Run, error) {
		r := b.row(id)
		var read *model.Run
		if r != nil && r.TenantID == tenantID {
			read = deepCopy(t, r)
		}
		if f := b.afterRead; f != nil {
			b.afterRead = nil
			f()
		}
		if read == nil {
			return nil, runner.ErrRunNotFound
		}
		return read, nil
	}).Maybe()
	e.Set(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, tenantID string, id bson.ObjectID, set bson.D) error {
		if r := b.row(id); r != nil && r.TenantID == tenantID {
			b.apply(r, set)
		}
		return nil
	}).Maybe()
	e.ReportByRunner(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(b.report).Maybe()
	return b
}

func (b *runBook) add(r *model.Run) {
	if r.ID.IsZero() {
		r.ID = bson.NewObjectID()
	}
	r.Live = model.IsLive(r.State)
	b.rows = append(b.rows, deepCopy(b.t, r))
}

func (b *runBook) row(id bson.ObjectID) *model.Run {
	i := slices.IndexFunc(b.rows, func(r *model.Run) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return b.rows[i]
}

// report writes only over the run that the report was judged on, as the storage does.
func (b *runBook) report(ctx context.Context, seen *model.Run, runnerID bson.ObjectID, set bson.D) (*model.Run, error) {
	r := b.row(seen.ID)
	if r == nil || r.RunnerID == nil || *r.RunnerID != runnerID {
		return nil, runner.ErrRunNotFound
	}
	state, issue := r.State, r.KeeperIssue
	for _, e := range set {
		if n, ok := e.Value.(int64); ok && e.Key == model.LastReportField && r.LastReport >= n {
			return nil, runner.ErrRunMoved
		}
		if e.Key == "state" {
			state = e.Value.(string)
		}
		if e.Key == "keeperIssue" {
			issue = e.Value.(string)
		}
	}
	if epoch, _ := proto.LeaseEpoch(ctx); !r.Live || r.LeaseEpoch != epoch || r.TenantID != seen.TenantID {
		return nil, runner.ErrRunNotFound
	}
	if r.State != seen.State || r.KeeperIssue != seen.KeeperIssue || r.Moves != seen.Moves {
		return nil, runner.ErrRunMoved
	}
	if state != r.State || issue != r.KeeperIssue {
		r.Moves++
	}
	b.apply(r, set)
	return deepCopy(b.t, r), nil
}

// retried is what a confirmed retry of a lost agent leaves on the run.
func (b *runBook) retried(id bson.ObjectID) {
	r := b.row(id)
	r.KeeperIssue, r.Reason = "", ""
	r.KeeperRetries++
	r.Moves++
}

// apply sets fields on a stored run, dotted names too.
func (b *runBook) apply(r *model.Run, set bson.D) {
	raw, err := bson.Marshal(r)
	require.NoError(b.t, err)
	var doc bson.D
	require.NoError(b.t, bson.Unmarshal(raw, &doc))
	for _, e := range set {
		doc = put(doc, strings.Split(e.Key, "."), e.Value)
	}
	raw, err = bson.Marshal(doc)
	require.NoError(b.t, err)
	var next model.Run
	require.NoError(b.t, bson.Unmarshal(raw, &next))
	next.Live = model.IsLive(next.State)
	*r = next
}

func put(doc bson.D, path []string, v any) bson.D {
	i := slices.IndexFunc(doc, func(e bson.E) bool { return e.Key == path[0] })
	if i < 0 {
		doc, i = append(doc, bson.E{Key: path[0], Value: bson.D{}}), len(doc)
	}
	if len(path) == 1 {
		doc[i].Value = v
		return doc
	}
	child, _ := doc[i].Value.(bson.D)
	doc[i].Value = put(child, path[1:], v)
	return doc
}

// deepCopy is a record as a second read of the database would give it.
func deepCopy[T any](t *testing.T, v *T) *T {
	t.Helper()
	raw, err := bson.Marshal(v)
	require.NoError(t, err)
	out := new(T)
	require.NoError(t, bson.Unmarshal(raw, out))
	return out
}
