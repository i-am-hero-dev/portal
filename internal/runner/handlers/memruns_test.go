package handlers_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

// memRuns keeps the runs behind a mockery mock of runner.RunStorage, with the
// conditions the MongoDB storage puts on its writes and reads. Those conditions
// are tested on a real server in internal/runner/storage.
type memRuns struct {
	t    *testing.T
	mu   sync.Mutex
	runs []*model.Run // in the order they were created
}

// lastMem holds the runs of the newest runEnv, for tests that count them.
var lastMem *memRuns

// newRunStore returns a mock of the run storage that remembers what it is given.
func newRunStore(t *testing.T) *mocks.RunStorage {
	t.Helper()
	m := &memRuns{t: t}
	lastMem = m
	s := mocks.NewRunStorage(t)
	m.expectWrites(s)
	m.expectReads(s)
	m.expectNoHistory(s)
	return s
}

// copyRun is a run the way it comes back from the database.
func (m *memRuns) copyRun(r *model.Run) *model.Run {
	raw, err := bson.Marshal(r)
	assert.NoError(m.t, err)
	out := &model.Run{}
	assert.NoError(m.t, bson.Unmarshal(raw, out))
	return out
}

// find is the stored run of the tenant, nil when it has none; the caller holds mu.
func (m *memRuns) find(tenantID string, id bson.ObjectID) *model.Run {
	for _, r := range m.runs {
		if r.ID == id && r.TenantID == tenantID {
			return r
		}
	}
	return nil
}

// apply is $set on the stored run, with dotted keys.
func (m *memRuns) apply(r *model.Run, set bson.D) {
	raw, err := bson.Marshal(r)
	assert.NoError(m.t, err)
	var doc bson.D
	assert.NoError(m.t, bson.Unmarshal(raw, &doc))
	for _, e := range set {
		doc = setPath(doc, strings.Split(e.Key, "."), e.Value)
	}
	raw, err = bson.Marshal(doc)
	assert.NoError(m.t, err)
	next := model.Run{}
	assert.NoError(m.t, bson.Unmarshal(raw, &next))
	*r = next
}

func setPath(doc bson.D, path []string, v any) bson.D {
	i := slices.IndexFunc(doc, func(e bson.E) bool { return e.Key == path[0] })
	if i < 0 {
		doc = append(doc, bson.E{Key: path[0]})
		i = len(doc) - 1
	}
	if len(path) == 1 {
		doc[i].Value = v
		return doc
	}
	inner, _ := doc[i].Value.(bson.D)
	doc[i].Value = setPath(inner, path[1:], v)
	return doc
}

func setValue(set bson.D, key string) (any, bool) {
	i := slices.IndexFunc(set, func(e bson.E) bool { return e.Key == key })
	if i < 0 {
		return nil, false
	}
	return set[i].Value, true
}

// withLive keeps Live in step with a changed state.
func withLive(set bson.D) bson.D {
	if v, ok := setValue(set, "state"); ok {
		if st, is := v.(string); is {
			return append(slices.Clone(set), bson.E{Key: "live", Value: model.IsLive(st)})
		}
	}
	return set
}

// create refuses a second live run of a task in a lane, or of a slot.
func (m *memRuns) create(_ context.Context, r *model.Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.Live = model.IsLive(r.State)
	for _, o := range m.runs {
		if !o.Live || !r.Live {
			continue
		}
		if r.Slot != "" && o.TenantID == r.TenantID && o.Slot == r.Slot {
			return runner.ErrSlotTaken
		}
		if o.TaskID == r.TaskID && o.Lane == r.Lane {
			return runner.ErrRunLive
		}
	}
	if r.ID.IsZero() {
		r.ID = bson.NewObjectID()
	}
	m.runs = append(m.runs, m.copyRun(r))
	return nil
}

func (m *memRuns) get(_ context.Context, tenantID string, id bson.ObjectID) (*model.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(tenantID, id); r != nil {
		return m.copyRun(r), nil
	}
	return nil, runner.ErrRunNotFound
}

var anything = mock.Anything
