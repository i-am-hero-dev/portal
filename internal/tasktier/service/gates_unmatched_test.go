package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

func TestJudgeMerge_UnmatchedGuess(t *testing.T) {
	for name, tc := range map[string]struct {
		unmatched string
		heads     [][]string // the files of each head, judged one after another
		holds     string     // of the last head
	}{
		"the guess stands without the key": {"", [][]string{{"a.go"}}, "only a guess"},
		"no path is hit":                   {"fix", [][]string{{"a.go"}}, ""},
		"a path is hit":                    {"fix", [][]string{{"db/migrations/1.sql"}}, "db/migrations/1.sql is tier contract"},
		"a later head adds a migration":    {"fix", [][]string{{"a.go"}, {"a.go", "db/migrations/1.sql"}}, "db/migrations/1.sql is tier contract"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _, task, sets := newValueSvc(t, "o/r")
			set := tasktier.Builtin()
			for i := range set {
				if set[i].Name == "contract" {
					set[i].Unmatched = tc.unmatched
				}
			}
			sets.user = &tasktier.UserRow{Tiers: set}
			ctx := ctxAs(actor.TypeSystem)
			require.NoError(t, svc.SetGates(ctx, bson.NewObjectID(), true))
			task.Tier = nilValues("contract")
			var v tasktier.Verdict
			for i, files := range tc.heads {
				d := tasksDiff(files...)
				d.SHAs = []string{"abc000" + string(rune('1'+i))}
				var err error
				v, err = svc.JudgeMerge(ctx, task, d)
				require.NoError(t, err)
			}
			if tc.holds == "" {
				assert.Empty(t, v.Hold)
				assert.Empty(t, v.Session, "iamhero merges it by itself")
				return
			}
			assert.Contains(t, v.Hold, tc.holds)
		})
	}
}

// Closing follows the stored read: only a full, empty one of the set in force drops the guess.
func TestCloseNeedsPerson_UnmatchedGuess(t *testing.T) {
	set := tasktier.Builtin()
	for i := range set {
		if set[i].Name == "contract" {
			set[i].Unmatched = "fix"
		}
	}
	for name, tc := range map[string]struct {
		actual tasktier.Actual
		person bool
	}{
		"read, nothing hit":       {tasktier.Actual{State: tasktier.StateComplete, Version: set.Version(), Gen: "g"}, false},
		"not read yet":            {tasktier.Actual{State: tasktier.StatePending, Gen: "g"}, true},
		"read under an older set": {tasktier.Actual{State: tasktier.StateComplete, Version: "old", Gen: "g"}, true},
		"a path was hit":          {tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}, Version: set.Version(), Gen: "g"}, true},
	} {
		svc, _, task, sets := newValueSvc(t, "o/r")
		sets.user = &tasktier.UserRow{Tiers: set}
		ctx := ctxAs(actor.TypeSystem)
		require.NoError(t, svc.SetGates(ctx, bson.NewObjectID(), true))
		task.Tier = &tasktier.Values{Predicted: "contract", Actual: tc.actual}
		_, needed, err := svc.CloseNeedsPerson(ctx, task)
		require.NoError(t, err)
		assert.Equal(t, tc.person, needed, name)
	}
}
