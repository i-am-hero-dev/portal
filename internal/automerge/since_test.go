package automerge

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

// GitHub starts the run at once, and its answer to the label takes most of the lease.
func TestNewRun_TheAnswerToTheLabelIsLate(t *testing.T) {
	w, now := cutCIWorld(t)
	w.gh.repo.checks, w.gh.repo.pr.Labels = w.gh.repo.checks[:1], nil
	began := now.Add(2 * time.Second)
	w.gh.repo.labelling = func() { *now = now.Add(40 * time.Second) }
	require.Equal(t, ciPutWait, w.run(t).Reason)

	// The files say nothing of the label any more, and build is not listed.
	w.gh.repo.files = map[string]string{workflowPath(1): otherFile}
	w.addCheck(1, "e2e", "completed", "failure", limitLog)
	w.gh.repo.runs[1] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "failure", CreatedAt: began}
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Empty(t, w.gh.repo.reran, "no job of the old merge")
	w.onceByLabel(t, "")
}

func TestStartCI_SinceIsOfTheFirstLabel(t *testing.T) {
	for name, first := range map[string]func(*world){
		"the answer came":     func(*world) {},
		"the answer was lost": func(w *world) { w.gh.repo.labelFail = errors.New("no answer") },
		"the call failed":     func(w *world) { w.gh.repo.labelDown = errors.New("502") },
	} {
		w := labelWorld(t)
		now := w.clock()
		start := *now
		first(w)
		w.gh.repo.labelling = func() { *now = now.Add(40 * time.Second) }
		w.run(t)
		*now = now.Add(model.CIAskAgain)
		require.Equal(t, ciPutWait, w.run(t).Reason, name)
		asked := w.recs.rec.CIAskOf("alice/portal", 7)
		assert.Equal(t, start, asked.Began(), name)
		assert.Equal(t, *now, asked.At, "%s: the wait for its run begins with the last answer", name)

		*now = now.Add(time.Hour)
		w.push(sha2)
		w.run(t)
		asked = w.recs.rec.CIAskOf("alice/portal", 7)
		require.Equal(t, sha2, asked.SHA, name)
		assert.Equal(t, *now, asked.Began(), "%s: another head begins anew", name)
	}
}

// A record of an older version has only the time of the answer.
func TestStartCI_SinceOfAnOldRecord(t *testing.T) {
	w := labelWorld(t)
	now := w.clock()
	old := *now
	w.asked(&model.CIAsk{Repo: "alice/portal", Number: 7, SHA: sha1, At: old, Put: true})
	assert.Equal(t, old, w.recs.rec.CIAskOf("alice/portal", 7).Began())
	w.gh.repo.pr.Labels = []string{"ci"}
	*now = now.Add(model.CIAskAgain)
	require.Equal(t, ciPutWait, w.run(t).Reason)
	assert.Equal(t, old, w.recs.rec.CIAskOf("alice/portal", 7).Began())
}

// asked puts what was asked for before into the record, and leaves the lease of the label.
func (w *world) asked(a *model.CIAsk) {
	for i := range w.recs.rec.CIAsks {
		if have := &w.recs.rec.CIAsks[i]; have.Number == a.Number {
			a.Lease, a.LeaseEnds = have.Lease, have.LeaseEnds
			*have = *a
			return
		}
	}
	w.recs.rec.CIAsks = append(w.recs.rec.CIAsks, *a)
}
