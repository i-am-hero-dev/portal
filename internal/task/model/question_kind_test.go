package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only what two models settle is answered by somebody else than the owner; a question
// from before there were kinds gets its kind from who answers it.
func TestMaySettle(t *testing.T) {
	hands := func(kind string) Question { return Question{ID: "Q1", OwnerHands: "the yes", Kind: kind} }
	for name, c := range map[string]struct {
		q     Question
		named string
		kind  string
		why   string
	}{
		"a decision":               {q: Question{ID: "Q1"}},
		"a decision with a kind":   {q: Question{ID: "Q1"}, named: KindPermission, why: "has no owner_hands"},
		"an agreed kind":           {q: hands(KindInstall), kind: KindInstall},
		"no kind given":            {q: hands(""), why: "give kind"},
		"the caller names it":      {q: hands(""), named: KindException, kind: KindException},
		"the caller names another": {q: hands(KindSecret), named: KindInstall, why: "is of kind secret, not install"},
		"a kind of the owner":      {q: hands(KindSecret), why: "of kind secret: only the owner"},
		"named as the owner's":     {q: hands(""), named: KindMoney, why: "only the owner gives that"},
		"no such kind":             {q: hands(""), named: "yes", why: "there is no kind yes"},
		"it approves commits":      {q: Question{ID: "Q1", OwnerHands: "the yes", Commits: []string{"a1b2c3d4"}}, named: KindPermission, why: "approves commits or publishes"},
		"it publishes":             {q: Question{ID: "Q1", Publish: &Publish{}}, why: "approves commits or publishes"},
	} {
		t.Run(name, func(t *testing.T) {
			kind, err := c.q.MaySettle(c.named)
			if c.why != "" {
				require.ErrorContains(t, err, c.why)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.kind, kind)
		})
	}
}
