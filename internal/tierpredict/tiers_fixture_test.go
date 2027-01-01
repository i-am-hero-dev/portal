package tierpredict_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tierpredict/mocks"
)

// tierState is what the Tiers mock answers from; it writes predicted values on tasks.
type tierState struct {
	mock  *mocks.Tiers
	set   tasktier.Set
	tasks *taskState
	// reading: the repo's tier file was not read yet.
	reading bool
	// off: the project has no repo in force.
	off bool
}

func newTiers(t *testing.T, set tasktier.Set, tasks *taskState) *tierState {
	t.Helper()
	s := &tierState{mock: mocks.NewTiers(t), set: set, tasks: tasks}
	s.mock.EXPECT().Applies(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *taskmodel.Task) (bool, error) {
		return !s.off, nil
	}).Maybe()
	s.mock.EXPECT().Active(mock.Anything, mock.Anything).RunAndReturn(s.active).Maybe()
	s.mock.EXPECT().MarkPredictionStarted(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.markStarted).Maybe()
	s.mock.EXPECT().MarkCreationStarted(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.markStarted).Maybe()
	s.mock.EXPECT().RecordPredictedGen(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.record).Maybe()
	s.mock.EXPECT().TakeOverPrediction(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.takeOver).Maybe()
	return s
}

func (s *tierState) active(context.Context, bson.ObjectID) (tasktier.Active, error) {
	if s.reading {
		return tasktier.Active{Source: tasktier.SourceUnavailable, Reading: true}, nil
	}
	return tasktier.Active{Set: s.set}, nil
}

// values are the stored tier values of t; the caller holds tasks.mu.
func (s *tierState) values(t *taskmodel.Task) *tasktier.Values {
	st := s.tasks.byID[t.ID.Hex()]
	if st.Tier == nil {
		st.Tier = &tasktier.Values{}
	}
	return st.Tier
}

// markStarted makes gen the newest started run, unless a newer one is.
func (s *tierState) markStarted(_ context.Context, t *taskmodel.Task, gen string) (bool, error) {
	s.tasks.mu.Lock()
	defer s.tasks.mu.Unlock()
	v := s.values(t)
	if v.StartedGen > gen {
		return false, nil
	}
	v.StartedGen = gen
	return true, nil
}

// record is the guarded write: refused while the owner has set a tier or a newer run wrote,
// and a no-op for the run that wrote already.
func (s *tierState) record(_ context.Context, t *taskmodel.Task, gen, name, reason string) (bool, error) {
	s.tasks.mu.Lock()
	defer s.tasks.mu.Unlock()
	v := s.values(t)
	switch {
	case v.PredictedGen == gen:
		return true, nil
	case v.Owner != "", v.PredictedGen > gen, v.StartedGen != "" && v.StartedGen != gen:
		return false, nil
	}
	v.Predicted, v.PredictedGen = name, gen
	v.History = append(v.History, tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{name}, Reason: reason})
	return true, nil
}

// takeOver mirrors the storage rule: only while the started mark is oldGen (or unset) and no
// run after oldGen has written.
func (s *tierState) takeOver(_ context.Context, t *taskmodel.Task, oldGen, newGen string) (bool, error) {
	s.tasks.mu.Lock()
	defer s.tasks.mu.Unlock()
	v := s.values(t)
	if (v.StartedGen != "" && v.StartedGen != oldGen && v.StartedGen != newGen) || v.PredictedGen > newGen {
		return false, nil
	}
	v.StartedGen = newGen
	return true, nil
}
