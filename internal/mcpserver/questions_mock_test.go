package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ask_owner stores a prepared question or a recorded decision; one question without its
// evidence refuses the whole call.
func TestMCP_AskOwnerNeedsEvidence(t *testing.T) {
	r := newRig(t)
	var got []task.QuestionInput
	r.serve()
	full := map[string]any{"text": "Repo or vault?", "why": "the repo is public", "tried": "the docs name no place", "recommended": "the private repo", "owner_hands": "access to the repo", "kind": "access"}

	text := r.refused("ask_owner", askArgs(full, map[string]any{"text": "Pause between retries?", "why": "the server blocks us"}))
	assert.Contains(t, text, "question 2 has no tried, recommended")

	r.asks(&got)
	assert.Contains(t, r.must("ask_owner", askArgs(map[string]any{"text": "Pause between retries?", "answer": "120 min"})), "nobody is asked")
	require.Len(t, got, 1)
	assert.Equal(t, "120 min", got[0].Answer)
	assert.Empty(t, got[0].Positions)

	r.asks(&got)
	assert.Contains(t, r.must("ask_owner", askArgs(full)), "the owner sees them")
	assert.Equal(t, task.QuestionInput{Text: "Repo or vault?", Why: "the repo is public", Tried: "the docs name no place", Recommended: "the private repo", OwnerHands: "access to the repo", Kind: "access"}, got[0])
}

// The version to publish and the question a new answer replaces reach the service as
// cleaned, and what the service refuses is said.
func TestMCP_AskOwnerPublishAndReplaces(t *testing.T) {
	r := newRig(t)
	var got []task.QuestionInput
	r.asks(&got)
	r.serve()
	ask := askArgs(map[string]any{
		"text": "Publish v1.2.0?", "why": "users wait for the fix", "tried": "review ok", "recommended": "Yes", "owner_hands": "permission to publish", "replaces": "Q1",
		"publish": map[string]any{"repo": "Acme/Lib", "version": "v1.2.0", "sha": "A1B2C3D4E5F60718293A4B5C6D7E8F9001122334"},
	})

	r.must("ask_owner", ask)
	assert.Equal(t, &taskmodel.Publish{Repo: "acme/lib", Version: "v1.2.0", SHA: "a1b2c3d4e5f60718293a4b5c6d7e8f9001122334"}, got[0].Publish)
	assert.Equal(t, "Q1", got[0].Replaces)

	r.tasks.QuestionDesk.EXPECT().AskQuestions(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil, nil, errx.Validation("publish: this server publishes no library")).Once()
	assert.Contains(t, r.refused("ask_owner", ask), "publishes no library")
}

// get_task shows where each question stands, what a yes would do, and the scenario that an
// answer of the owner became.
func TestMCP_GetTaskShowsQuestions(t *testing.T) {
	r := newRig(t)
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	r.work.Questions = []taskmodel.Question{
		{ID: "Q1", Text: "Keep old prices?", Answer: "Yes, keep them.", AnsweredWith: taskmodel.AnswerChat, AnsweredAt: &at},
		{
			ID: "Q2", Text: "Keep old prices?", Tried: "the old lists", Answer: "No, drop them.", AnsweredWith: taskmodel.AnswerRecommended, AnsweredAt: &at, Replaces: "Q1",
			Commits: []string{"aaaaaaaa"}, Publish: &taskmodel.Publish{Repo: "acme/lib", Version: "v1.2.0"},
		},
	}
	r.work.Scenarios = []taskmodel.Scenario{{ID: "S2", Tag: "decided", Text: "No, drop them.", Question: "Q2"}}
	r.commented()

	got := r.serve().must("get_task", map[string]any{"task_key": "WORK-1"})
	for _, want := range []string{
		`"answered_with":"chat"`, `"replaced_by":"Q2"`, `"tried":"the old lists"`, `"commits":["aaaaaaaa"]`,
		`"publish":{"repo":"acme/lib","version":"v1.2.0"`, `"id":"S2","tag":"decided"`, `"question":"Q2"`,
	} {
		assert.Contains(t, got, want)
	}
}

// ask_owner stores the full sha of a commit after production, and nothing when a commit is
// one that a review can clear.
func TestMCP_AskOwnerCommitsToApprove(t *testing.T) {
	r := newRig(t)
	releases := mocks.NewReleases(t)
	full := "abcdef0123456789abcdef0123456789abcdef01"
	commit := releasemodel.Commit{SHA: full}
	line := &releasemodel.Line{Commits: []releasemodel.Commit{commit}}
	state := func(reason release.Reason) *release.State {
		return &release.State{Line: line, Standings: []release.Standing{{Commit: &commit, Block: &release.Block{Reason: reason}}}}
	}
	ask := askArgs(map[string]any{"text": "Ship it?", "owner_hands": "the approval", "why": "the release waits", "tried": "read the diff", "recommended": "Approve it.", "commits": []string{full[:8]}})
	r.serve(func(s *mcpserver.Server) { s.WithReleases(releases) })

	releases.EXPECT().Candidate(mock.Anything, r.project.ID).Return(state(release.ReasonNoReview), nil).Once()
	assert.Contains(t, r.refused("ask_owner", ask), "get a review of it by another model")

	var got []task.QuestionInput
	r.asks(&got)
	releases.EXPECT().Candidate(mock.Anything, r.project.ID).Return(state(release.ReasonBack), nil).Once()
	r.must("ask_owner", ask)
	assert.Equal(t, []string{full}, got[0].Commits)
}
