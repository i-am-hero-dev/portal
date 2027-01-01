package tasktier_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

func TestResolve(t *testing.T) {
	set := tasktier.Builtin()
	complete := func(names ...string) tasktier.Actual {
		return tasktier.Actual{State: tasktier.StateComplete, Names: names}
	}
	cases := []struct {
		name     string
		v        *tasktier.Values
		hasRepo  bool
		from     string
		names    []string
		known    bool
		flags    tasktier.Flags
		notInSet []string
		mismatch bool
	}{
		{name: "no values", v: nil, hasRepo: true, from: tasktier.FromNone},
		{name: "no repo: nothing in force", v: &tasktier.Values{Owner: "fix"}, hasRepo: false, from: tasktier.FromNone},
		{
			name: "owner wins over predicted and actual", hasRepo: true,
			v:    &tasktier.Values{Predicted: "addition", Owner: "fix", Actual: complete("contract")},
			from: tasktier.FromOwner, names: []string{"fix"}, known: true, flags: tasktier.Flags{Automerge: true}, mismatch: true,
		},
		{
			name: "actual wins over predicted", hasRepo: true,
			v:    &tasktier.Values{Predicted: "fix", Actual: complete("contract")},
			from: tasktier.FromActual, names: []string{"contract"}, known: true, flags: tasktier.Flags{PersonCheck: true}, mismatch: true,
		},
		{
			name: "several actual tiers combine strictly", hasRepo: true,
			v:    &tasktier.Values{Actual: complete("fix", "multi", "contract")},
			from: tasktier.FromActual, names: []string{"fix", "multi", "contract"}, known: true,
			flags: tasktier.Flags{Automerge: false, Split: true, PersonCheck: true},
		},
		{
			name: "two automerge tiers keep automerge", hasRepo: true,
			v:    &tasktier.Values{Actual: complete("fix", "addition")},
			from: tasktier.FromActual, names: []string{"fix", "addition"}, known: true, flags: tasktier.Flags{Automerge: true},
		},
		{
			name: "empty complete diff falls back to predicted", hasRepo: true,
			v:    &tasktier.Values{Predicted: "addition", Actual: complete()},
			from: tasktier.FromPredicted, names: []string{"addition"}, known: true, flags: tasktier.Flags{Automerge: true},
		},
		{
			name: "unavailable is unknown, not the prediction", hasRepo: true,
			v:    &tasktier.Values{Predicted: "fix", Actual: tasktier.Actual{State: tasktier.StateUnavailable}},
			from: tasktier.FromPredicted, names: []string{"fix"}, known: false,
		},
		{
			name: "pending (empty state) is unknown", hasRepo: true,
			v:    &tasktier.Values{Predicted: "fix"},
			from: tasktier.FromPredicted, names: []string{"fix"}, known: false,
		},
		{
			name: "not applicable uses predicted", hasRepo: true,
			v:    &tasktier.Values{Predicted: "fix", Actual: tasktier.Actual{State: tasktier.StateNotApplicable}},
			from: tasktier.FromPredicted, names: []string{"fix"}, known: true, flags: tasktier.Flags{Automerge: true},
		},
		{
			name: "owner tier removed from the set counts as no tier", hasRepo: true,
			v:    &tasktier.Values{Owner: "ux"},
			from: tasktier.FromOwner, names: []string{"ux"}, known: false, notInSet: []string{"ux"},
		},
		{
			name: "one actual name missing from the set makes the whole set unknown", hasRepo: true,
			v:    &tasktier.Values{Actual: complete("fix", "ux")},
			from: tasktier.FromActual, names: []string{"fix", "ux"}, known: false, notInSet: []string{"ux"},
		},
		{
			name: "same single name is no mismatch", hasRepo: true,
			v:    &tasktier.Values{Predicted: "fix", Actual: complete("fix")},
			from: tasktier.FromActual, names: []string{"fix"}, known: true, flags: tasktier.Flags{Automerge: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := tasktier.Resolve(tc.v, set, tc.hasRepo)
			assert.Equal(t, tc.hasRepo, e.Applies)
			assert.Equal(t, tc.from, e.From)
			assert.Equal(t, tc.known, e.Known)
			assert.Equal(t, tc.flags, e.Flags)
			assert.Equal(t, tc.notInSet, e.NotInSet)
			assert.Equal(t, tc.mismatch, e.Mismatch)
			if tc.names == nil {
				assert.Empty(t, e.Names)
			} else {
				assert.Equal(t, tc.names, e.Names)
			}
		})
	}
}
