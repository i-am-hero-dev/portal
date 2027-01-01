//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// A hosted ok of a newer minute does not answer the back of a session: the task is still
// sent back, and it is not counted as approved.
func TestStandingBack_AnOkOfAnotherReviewer(t *testing.T) {
	r := newHand(t)
	verdict := func(k *taskmodel.Task, v, who string, typ actor.Type, ago time.Duration) *taskmodel.Comment {
		return r.comment(k, &taskmodel.Comment{CreatedAt: r.now.Add(-ago), AuthorID: who, AuthorType: string(typ),
			Review: &taskmodel.Review{Verdict: v, SHA: handSHA}})
	}
	open := func(k *taskmodel.Task) {
		r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "taskID": k.ID, "taskKey": k.Key,
			"prs": bson.A{bson.M{"repo": "acme/app", "number": 5, "state": "open", "headSHA": handSHA, "branch": "hero/" + k.Key}}})
	}

	sent := r.put("DEMO-81", taskmodel.StatusInProgress, taskmodel.PriorityMedium, nil)
	open(sent)
	back := verdict(sent, taskmodel.ReviewBack, "t#codex-1", actor.TypeAgent, 5*time.Minute)
	verdict(sent, taskmodel.ReviewOK, "reviewer", actor.TypeSystem, time.Minute)
	got := r.unheld("one")
	assert.Equal(t, back.ID, got["DEMO-81"].Verdict)

	waits := r.put("DEMO-82", taskmodel.StatusReview, "", nil)
	open(waits)
	verdict(waits, taskmodel.ReviewBack, "t#codex-1", actor.TypeAgent, 5*time.Minute)
	verdict(waits, taskmodel.ReviewOK, "reviewer", actor.TypeSystem, time.Minute)
	assert.NotContains(t, r.pullsUnclosed(), "DEMO-82", "it has no ok that counts")
}
