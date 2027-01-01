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

// A back that was decided before a person's ok and published after it is resolved, and an
// imported one never stood.
func TestStandingBack_ALatePublishedBack(t *testing.T) {
	r := newHand(t)
	task := r.put("DEMO-83", taskmodel.StatusReview, "", nil)
	r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "taskID": task.ID, "taskKey": task.Key,
		"prs": bson.A{bson.M{"repo": "acme/app", "number": 6, "state": "open", "headSHA": handSHA, "branch": "hero/DEMO-83"}}})
	r.comment(task, &taskmodel.Comment{CreatedAt: r.now.Add(-3 * time.Minute), AuthorID: "alice", AuthorType: string(actor.TypeUser),
		Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: handSHA}})
	r.comment(task, &taskmodel.Comment{CreatedAt: r.now.Add(-time.Minute), AuthorID: "reviewer", AuthorType: string(actor.TypeSystem),
		Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: handSHA, DecidedAt: r.now.Add(-5 * time.Minute)}})
	r.comment(task, &taskmodel.Comment{CreatedAt: r.now.Add(-time.Minute), AuthorID: "t#codex-1", AuthorType: string(actor.TypeAgent), MergedFrom: "DEMO-9",
		Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: handSHA}})

	assert.NotContains(t, r.unheld("one"), "DEMO-83")
	assert.Contains(t, r.pullsUnclosed(), "DEMO-83", "its ok counts")
}
