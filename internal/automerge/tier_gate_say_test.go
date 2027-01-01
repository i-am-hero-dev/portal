package automerge

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// moveHead makes the PR's head, the trigger and the pushed branch sha the same new sha.
func moveHead(w *world, sha string) {
	w.gh.repo.pr.HeadSHA = sha
	w.in.SHA = sha
	w.recs.rec.Branches[0].LastSHA = sha
	w.gh.repo.checks = okChecks()
}

// A head that goes A, B, A is not said again: the entry of A is still there.
func TestTierGate_BackToAnEarlierHeadIsNotCommentedAgain(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	w.reserves("+a", "+b", "-a")
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	moveHead(w, sha2)
	w.run(t)
	require.Len(t, w.tasks.comments, 2, "a new head is said once")
	moveHead(w, sha1)
	w.run(t)
	assert.Len(t, w.tasks.comments, 2, "the first head again adds nothing")
}

// The entry is saved before the comment: when that fails nothing is said and the
// retry says it once. A failed comment gives its key back, so the retry says it
// once too.
func TestTierGate_SaveOrCommentFailureNeverRepeatsTheComment(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	w.reserves("+a", "-a")
	w.recs.failsNext()
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.Empty(t, w.tasks.comments, "nothing is said before the record has it")
	w.run(t)
	assert.Len(t, w.tasks.comments, 1, "the retry says it")
	assert.NotNil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1))
	w.run(t)
	assert.Len(t, w.tasks.comments, 1)

	w2, _ := tierWorld(t, "db/migrations/0042.sql")
	w2.reserves("+a", "ra", "+a", "-a")
	w2.tasks.failNext = 1
	_, err = w2.act.Run(context.Background(), w2.in)
	require.Error(t, err)
	assert.Empty(t, w2.tasks.comments)
	w2.run(t)
	assert.Len(t, w2.tasks.comments, 1)
	w2.run(t)
	assert.Len(t, w2.tasks.comments, 1)
}

// Two runs for the same head at once (the PR's own workflow and a wake-up) comment once:
// the other one comes after the nth read of the record, for every read of the first one.
func TestTierGate_ConcurrentRunsCommentOnce(t *testing.T) {
	// whether the first one then writes what it read before the other one came
	for i, stale := range []bool{false, false, false, true} {
		nth := i + 1
		t.Run(fmt.Sprintf("after read %d", nth), func(t *testing.T) {
			w, _ := tierWorld(t, "db/migrations/0042.sql")
			w.reserves("+a", "-a")
			w.afterFind(nth, func() {
				before := w.recs.version()
				w.run(t)
				if stale {
					w.recs.stale(before)
				}
			})
			w.run(t)
			require.Nil(t, w.recs.found, "the other one came")
			assert.Len(t, w.tasks.comments, 1)
		})
	}
}

// A run whose comment fails gives back only its own key and leaves the
// entries other runs wrote alone.
func TestTierGate_FailedCommentLeavesOtherEntriesAlone(t *testing.T) {
	w, _ := tierWorld(t, "db/migrations/0042.sql")
	w.reserves("+a", "ra")
	other := model.AutoMerge{Repo: "alice/other", Number: 3, SHA: sha2, Outcome: model.AutoMergeWaiting, Reason: tasktier.WaitPrefix + ": x"}
	w.recs.rec.SetAutoMerge(&other)
	w.tasks.failNext = 1
	_, err := w.act.Run(context.Background(), w.in)
	require.Error(t, err)
	assert.NotNil(t, w.recs.rec.FindAutoMerge("alice/other", 3, sha2), "the other PR's entry survives")
}

// The same head with reasons A, B, A says A once: the reason is in the key.
func TestSayOnce_SameHeadReasonsABAIsSaidOnce(t *testing.T) {
	w, _ := tierWorld(t, "a.go")
	w.reserves("+a", "+b", "-a")
	say := func(reason string) {
		e := model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeNotMerged, Reason: reason}
		told, err := w.act.sayOnce(tenant.Set(context.Background(), "u1"), w.tasks.task, &e, func() (string, error) { return "not merged: " + reason, nil })
		require.NoError(t, err)
		require.True(t, told)
	}
	say("A")
	say("B")
	say("A")
	assert.Equal(t, []string{"not merged: A", "not merged: B"}, w.tasks.comments)
}
