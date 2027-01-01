package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

// afterFind does something right after the record was read for the nth time from now.
func (w *world) afterFind(nth int, do func()) {
	w.recs.found = func() {
		if nth--; nth == 0 {
			w.recs.found = nil
			do()
		}
	}
}

// The report has read the record and decided that the pull request is not merged. Then the
// record changes, before the report writes or while it does. It says nothing that is wrong by then.
func TestReportUnreadable_TheWorldMovesBeforeItWrites(t *testing.T) {
	for name, tc := range map[string]struct {
		happens func(w *world)
		then    string // what the task is told later, "" for nothing
	}{
		"the event says merged": {happens: func(w *world) {
			w.recs.rec.MergePR(&model.PR{Repo: "alice/portal", Number: 7, State: model.PRMerged, HeadSHA: sha1, MergeSHA: squashSHA, At: w.act.now()})
		}},
		"a merge of another head starts": {happens: func(w *world) {
			w.recs.rec.StartMerging(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha2, Outcome: model.AutoMergeMerging, At: w.act.now(), Attempt: bson.NewObjectID()})
		}, then: "Look on GitHub whether it is merged"},
	} {
		for when, nth := range map[string]int{"before it writes": 1, "while it writes": 2} {
			t.Run(name+" "+when, func(t *testing.T) {
				w, _, now := unanswered(t, sha2)
				w.recs.rec.AutoMerges = nil
				w.afterFind(nth, func() {
					tc.happens(w)
					before := w.recs.changed()
					if nth == 2 { // the write of what was read before it happened
						w.recs.stale(before)
					}
				})
				require.True(t, reportWaits(w.act.ReportUnreadable(context.Background(), w.in, "502")))
				require.Nil(t, w.recs.found, "it happened")
				assert.Empty(t, w.tasks.comments)
				assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1))

				*now = now.Add(3 * time.Minute)
				require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
				if tc.then == "" {
					assert.Empty(t, w.tasks.comments)
					return
				}
				require.Len(t, w.tasks.comments, 1)
				assert.Contains(t, w.tasks.comments[0], tc.then)
			})
		}
	}
}

// GitHub shows the pull request open while a merge call of another head goes on, and the
// call is over when the report decides. It may have merged after that read.
func TestReportUnreadable_ReadBeforeTheCallEnded(t *testing.T) {
	w, _, now := unanswered(t, sha2)
	w.act.GitHub = w.gh
	w.recs.rec.FindAutoMerge("alice/portal", 7, sha2).At = now.Add(-119 * time.Second)
	w.gh.repo.reading = func() { *now = now.Add(2 * time.Second) }

	require.True(t, reportWaits(w.act.ReportUnreadable(context.Background(), w.in, "502")))
	assert.Empty(t, w.tasks.comments)

	require.NoError(t, w.act.ReportUnreadable(context.Background(), w.in, "502"))
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "PR #7 not merged: 502")
}
