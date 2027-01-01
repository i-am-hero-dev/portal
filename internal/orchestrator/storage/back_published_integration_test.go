//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// A hosted back that was published after it was decided still gets its author: what a run
// is told of is dated by the comment.
func TestStandingBack_ThePublicationTime(t *testing.T) {
	r := newHand(t)
	task := r.put("DEMO-84", taskmodel.StatusInProgress, taskmodel.PriorityMedium, nil)
	published := r.now.Add(-time.Minute).Truncate(time.Millisecond)
	r.comment(task, &taskmodel.Comment{CreatedAt: published, AuthorID: "reviewer", AuthorType: string(actor.TypeSystem),
		Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: handSHA, DecidedAt: published.Add(-5 * time.Minute)}})

	got := r.unheld("one")["DEMO-84"]
	assert.WithinDuration(t, published, got.At, 0)
}
