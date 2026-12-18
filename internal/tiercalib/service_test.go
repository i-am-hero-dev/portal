package tiercalib

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tierpredict"
)

type fakeRows struct{ tasks []*taskmodel.Task }

func (f fakeRows) EachTierRow(_ context.Context, _ string, fn func(*taskmodel.Task) error) error {
	for _, t := range f.tasks {
		if err := fn(t); err != nil {
			return err
		}
	}
	return nil
}

func (f fakeRows) TierListRows(_ context.Context, _ string, keys []string) ([]*taskmodel.Task, error) {
	var out []*taskmodel.Task
	for _, t := range f.tasks {
		for _, k := range keys {
			if t.Key == k {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

type fakeRuns struct{ runs []*tierpredict.Run }

func (f fakeRuns) ListSplitRuns(context.Context) ([]*tierpredict.Run, error) { return f.runs, nil }

// The service streams the tasks through the accumulator: a group of 101 tasks
// comes back whole, and the report counts are the same with or without a group.
func TestService_ReportStreamsAndKeepsOnlyTheWantedGroup(t *testing.T) {
	var tasks []*taskmodel.Task
	for i := 1; i <= 101; i++ {
		tasks = append(tasks, done(fmt.Sprintf("P-%d", i), "fix", tasktier.StateComplete, "fix"))
	}
	tasks[0].ID = bson.NewObjectID()
	s := &Service{Tasks: fakeRows{tasks}, Runs: fakeRuns{}}
	plain, err := s.Report(context.Background(), "p", nil)
	require.NoError(t, err)
	want := Group{KindTotal, "", "exact"}
	withGroup, err := s.Report(context.Background(), "p", &want)
	require.NoError(t, err)
	assert.Equal(t, plain.Total.Exact.N, withGroup.Total.Exact.N)
	assert.Equal(t, 101, withGroup.Total.Exact.N)
	assert.Len(t, withGroup.Wanted.Keys, 101)
	assert.Empty(t, plain.Wanted.Keys)
}

// Rows comes back in the order of the keys asked for; a key without a task is
// left out.
func TestService_RowsKeepTheOrderOfTheKeys(t *testing.T) {
	a, b := done("P-1", "fix", tasktier.StateComplete, "fix"), done("P-2", "fix", tasktier.StateComplete, "fix")
	s := &Service{Tasks: fakeRows{[]*taskmodel.Task{a, b}}, Runs: fakeRuns{}}
	rows, err := s.Rows(context.Background(), "p", []string{"P-2", "P-9", "P-1"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, []string{"P-2", "P-1"}, []string{rows[0].Key, rows[1].Key})
}
