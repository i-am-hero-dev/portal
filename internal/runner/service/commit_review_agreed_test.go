package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func TestCommitReviews_QuotesAgreedDecisions(t *testing.T) {
	at := time.Date(2026, 1, 2, 17, 21, 0, 0, time.UTC)
	say := func(author, name, body string) *taskmodel.Comment {
		at = at.Add(time.Minute)
		return &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, AuthorName: name, Body: body, CreatedAt: at}
	}
	started := func(comments ...*taskmodel.Comment) []model.AgreedDecision {
		s, d, st, _, in := commitSetup(t)
		d.comments[in.Task.ID] = comments
		require.NoError(t, s.Start(tenant.Set(t.Context(), "alice"), in))
		return st.run.CommitReview.Agreed
	}
	asked := say("tok#s1", "bob", "Races outside the diff go to DEMO-31.")
	assert.Empty(t, started())
	assert.Empty(t, started(asked), "nobody agreed yet")

	yes := say("tok#codex-1", "carol", "Agree with option 2."+strings.Repeat("я", taskmodel.MaxCommentBodyLength-20))
	got := started(asked, yes)
	require.Len(t, got, 1)
	require.Len(t, got[0].Comments, 2)
	assert.Equal(t, model.DecisionComment{ID: asked.ID.Hex(), By: "bob", Model: "Claude", At: asked.CreatedAt, Text: asked.Body}, got[0].Comments[0])
	assert.Equal(t, "Codex", got[0].Comments[1].Model)
	assert.Equal(t, yes.Body, got[0].Comments[1].Text, "the longest comment there can be, whole")

	// The first one applies, the five after it are about something else.
	many := append(make([]*taskmodel.Comment, 0, 12), asked, yes)
	for i := range 5 {
		many = append(many, say("tok#s1", "bob", fmt.Sprintf("Unrelated %d", i)), say("tok#codex-1", "carol", "Agree"))
	}
	got = started(many...)
	require.Len(t, got, 6)
	assert.Equal(t, asked.Body, got[0].Comments[0].Text)
	assert.Equal(t, "Unrelated 4", got[5].Comments[0].Text)
}

func TestAgreedDecisions_APromptThatCodexHeld(t *testing.T) {
	prompt := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: taskmodel.ReviewLimitAuthor, Body: "Accept it?"}
	yes := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: "tok#s1", Body: "Agree", CreatedAt: prompt.CreatedAt.Add(time.Millisecond)}
	said, task := []*taskmodel.Comment{prompt, yes}, &taskmodel.Task{}
	assert.Empty(t, agreedDecisions(said, task))
	task.PromptHolds = taskmodel.Prompts{prompt.ID.Hex(): taskmodel.ModelCodex}
	assert.Len(t, agreedDecisions(said, task), 1)
}
