package tierpredict_test

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
	"iamhero.dev/internal/tierpredict/mocks"
	"iamhero.dev/pkg/utc"
)

// runState is what the Store mock remembers, with the compare-and-set rules of the real store.
type runState struct {
	mu   sync.Mutex
	runs []*Run
}

func newRunStore(t *testing.T) (*mocks.Store, *runState) {
	t.Helper()
	m, s := mocks.NewStore(t), &runState{}
	m.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(s.start).Maybe()
	m.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.get).Maybe()
	m.EXPECT().Latest(mock.Anything, mock.Anything).RunAndReturn(s.latest).Maybe()
	m.EXPECT().Move(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.move).Maybe()
	m.EXPECT().ListProposed(mock.Anything).RunAndReturn(s.listProposed).Maybe()
	m.EXPECT().ListSettledUnwritten(mock.Anything).RunAndReturn(s.listSettledUnwritten).Maybe()
	return m, s
}

func copyRun(r *Run) *Run {
	c := *r
	c.Children = maps.Clone(r.Children)
	if c.Children == nil {
		c.Children = map[string]string{}
	}
	c.Parts = slices.Clone(r.Parts)
	return &c
}

// stored is the kept run itself, for a test to arrange or inspect; nil when there is none.
func (s *runState) stored(taskID, gen string) *Run {
	for _, r := range s.runs {
		if r.TaskID == taskID && r.Gen == gen {
			return r
		}
	}
	return nil
}

// newest is the kept run of the highest gen, nil when the task has none.
func (s *runState) newest(taskID string) *Run {
	var newest *Run
	for _, r := range s.runs {
		if r.TaskID == taskID && (newest == nil || r.Gen > newest.Gen) {
			newest = r
		}
	}
	return newest
}

func (s *runState) start(_ context.Context, r *Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.State, r.StartedAt = StateRunning, utc.Now()
	for _, o := range s.runs {
		if o.TaskID == r.TaskID && o.Gen < r.Gen && (o.State == StateRunning || o.State == StateApplying || o.State == StateProposed) {
			o.State = StateSuperseded
		}
	}
	if n := s.newest(r.TaskID); n != nil && n.Gen > r.Gen {
		r.State = StateSuperseded
	}
	s.runs = append(s.runs, copyRun(r))
	return nil
}

func (s *runState) get(_ context.Context, taskID, gen string) (*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.stored(taskID, gen)
	if r == nil {
		return nil, ErrNoRun
	}
	return copyRun(r), nil
}

func (s *runState) latest(_ context.Context, taskID string) (*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.newest(taskID)
	if r == nil {
		return nil, ErrNoRun
	}
	return copyRun(r), nil
}

func (s *runState) move(_ context.Context, taskID, gen string, from []string, to string, set bson.D) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.stored(taskID, gen)
	if r == nil || !slices.Contains(from, r.State) {
		return false, nil
	}
	r.State = to
	for _, e := range set {
		setField(r, e)
	}
	return true, nil
}

func setField(r *Run, e bson.E) {
	switch e.Key {
	case "note":
		r.Note = e.Value.(string)
	case "input":
		r.Input = e.Value.(string)
	case "final":
		r.Final = e.Value.(bool)
	case "parts":
		r.Parts = slices.Clone(e.Value.([]Part))
	case "tier":
		r.Tier = e.Value.(string)
	case "reason":
		r.Reason = e.Value.(string)
	case "model":
		r.Model = e.Value.(string)
	case "inTokens":
		r.InTokens = e.Value.(int64)
	case "outTokens":
		r.OutTokens = e.Value.(int64)
	}
}

func (s *runState) matching(keep func(*Run) bool) []*Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Run
	for _, r := range s.runs {
		if keep(r) {
			out = append(out, copyRun(r))
		}
	}
	return out
}

func (s *runState) listProposed(context.Context) ([]*Run, error) {
	return s.matching(func(r *Run) bool { return r.State == StateProposed }), nil
}

func (s *runState) listSettledUnwritten(context.Context) ([]*Run, error) {
	return s.matching(func(r *Run) bool { return r.State == StateApplied && len(r.Parts) > 0 && r.Note == "" }), nil
}
