package temporal

import (
	"context"
	"errors"
	"slices"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
)

var (
	errNotDone    = errors.New("no connection")
	errAnswerLost = errors.New("the answer was lost")
)

// moves expects one write of a checkpoint of the rules.
func (r *rig) moves(repo, from, to string) {
	r.store.EXPECT().Move(alice, r.id, 0, repo, sha(from), sha(to)).Return(nil).Once()
}

// takesFindings expects findings of the project to be written; found and findings say which.
func (r *rig) takesFindings() {
	ofProject := mock.MatchedBy(func(found []model.Finding) bool {
		return !slices.ContainsFunc(found, func(f model.Finding) bool { return f.ProjectID != r.id })
	})
	r.store.EXPECT().AddFindings(alice, ofProject).Return(nil)
}

// accept is a store that takes the result it is given.
func accept(_ context.Context, _ bson.ObjectID, res *model.Result) (*model.Result, bool, error) {
	return res, true, nil
}

// ends expects the result to be stored and reported.
func (r *rig) ends() {
	r.store.EXPECT().Finish(alice, r.id, mock.Anything).RunAndReturn(accept).Once()
	r.reports.EXPECT().Add(alice, r.id, mock.Anything).Return(nil).Once()
}

// refuses expects the result to be offered and not taken, so there is no report.
func (r *rig) refuses() {
	r.store.EXPECT().Finish(alice, r.id, mock.Anything).Return(nil, false, nil).Once()
}

// calls are the arguments of each call of a method, in order.
func calls(all []mock.Call, method string) []mock.Arguments {
	var out []mock.Arguments
	for i := range all {
		if all[i].Method == method {
			out = append(out, all[i].Arguments)
		}
	}
	return out
}

// result is the one that was last offered to the store.
func (r *rig) result() *model.Result {
	r.t.Helper()
	all := calls(r.store.Calls, "Finish")
	require.NotEmpty(r.t, all)
	res, ok := all[len(all)-1].Get(2).(*model.Result)
	require.True(r.t, ok)
	return res
}

// findings are all that were written in this step, in order.
func (r *rig) findings() []model.Finding {
	r.t.Helper()
	var out []model.Finding
	for _, args := range calls(r.store.Calls, "AddFindings") {
		found, ok := args.Get(1).([]model.Finding)
		require.True(r.t, ok)
		out = append(out, found...)
	}
	return out
}

func (r *rig) found() []string {
	r.t.Helper()
	out := []string{}
	for _, f := range r.findings() {
		out = append(out, f.SHA[:1]+" "+f.Rule+" "+f.Path)
	}
	return out
}

// passable says whether a person may go on after problem i, with s as what is stored.
func (r *rig) passable(s *model.Scan, i int) bool {
	r.t.Helper()
	res := r.result()
	require.Greater(r.t, len(res.Problems), i)
	return s.Passable(&res.Problems[i])
}
