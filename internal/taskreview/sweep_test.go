package taskreview

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// sweepWorld is a world whose task already has a verdict, plus the sweep store.
type sweepWorld struct {
	*world
	inbox map[string]string
}

func newSweepWorld(state string, prdAt time.Time) *sweepWorld {
	w := newWorld()
	w.t.TenantID = "t1"
	w.t.PRDReview = &taskmodel.PRDReview{State: state, Gen: "g1", Applied: true, At: utc.Now(), PRDAt: &prdAt}
	newPRD := prdAt.Add(time.Hour)
	w.proj.PRDUpdatedAt = &newPRD
	return &sweepWorld{world: w, inbox: map[string]string{}}
}

func (s *sweepWorld) PRDReviewedProjects(context.Context) ([]taskmodel.PRDReviewProject, error) {
	return []taskmodel.PRDReviewProject{{TenantID: "t1", ProjectID: s.t.ProjectID}}, nil
}

// StalePRDReviews answers like the database filter: judged against an older PRD
// than prdAt, and not yet proposed on for it.
func (s *sweepWorld) StalePRDReviews(_ context.Context, _ bson.ObjectID, prdAt time.Time, _ int64) ([]*taskmodel.Task, error) {
	r := s.t.PRDReview
	if r.PRDAt == nil || !r.PRDAt.Before(prdAt) || (r.Proposal != nil && !r.Proposal.PRDAt.Before(prdAt)) {
		return nil, nil
	}
	return []*taskmodel.Task{s.t}, nil
}

func (s *sweepWorld) ProposePRDReview(_ context.Context, _ bson.ObjectID, gen string, p *taskmodel.PRDProposal) (bool, error) {
	if s.t.PRDReview.Gen != gen {
		return false, nil
	}
	s.t.PRDReview.Proposal = p
	return true, nil
}

func (s *sweepWorld) PRDReviewedSince(context.Context, time.Time) ([]*taskmodel.Task, error) {
	return []*taskmodel.Task{s.t}, nil
}

func (s *sweepWorld) Add(_ context.Context, key, text string) error {
	s.inbox[key] = text
	return nil
}

func (s *sweepWorld) rechecker() *Rechecker { return &Rechecker{Reviewer: s.reviewer(), Store: s} }

func TestRecheck_ProposesAndMovesNothing(t *testing.T) {
	s := newSweepWorld(taskmodel.PRDReviewFits, utc.Now().Add(-48*time.Hour))
	s.answers = []string{`{"verdict":"against","reason":"The new PRD drops video editing."}`}
	n, err := s.rechecker().Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	p := s.t.PRDReview.Proposal
	require.NotNil(t, p)
	assert.Equal(t, taskmodel.PRDReviewAgainst, p.State)
	assert.Equal(t, taskmodel.PRDReviewFits, s.t.PRDReview.State, "the verdict stays")
	assert.Equal(t, taskmodel.StatusTodo, s.t.Status)
	assert.Empty(t, s.updates)
	assert.Empty(t, s.comments)

	// The same PRD is not looked at twice.
	_, err = s.rechecker().Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, s.asked)
}

func TestRecheck_LeavesATaskJudgedAgainstTheCurrentPRD(t *testing.T) {
	s := newSweepWorld(taskmodel.PRDReviewFits, utc.Now())
	*s.proj.PRDUpdatedAt = s.t.PRDReview.PRDAt.Add(-time.Hour)
	s.answers = []string{`{"verdict":"against","reason":"x"}`}
	_, err := s.rechecker().Run(context.Background())
	require.NoError(t, err)
	assert.Zero(t, s.asked)
}

func TestRecheck_UnusableAnswerMarksTheTaskLookedAt(t *testing.T) {
	s := newSweepWorld(taskmodel.PRDReviewFits, utc.Now().Add(-48*time.Hour))
	s.answers = []string{"no json"}
	_, err := s.rechecker().Run(context.Background())
	require.NoError(t, err)
	require.NotNil(t, s.t.PRDReview.Proposal)
	assert.Equal(t, taskmodel.PRDReviewUnavailable, s.t.PRDReview.Proposal.State)
	assert.False(t, s.t.PRDReview.Proposal.Differs(s.t.PRDReview.State), "an unusable answer is not news")
	asked := s.asked
	_, err = s.rechecker().Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, asked, s.asked, "not asked again until the PRD changes")
}

func TestRecheck_StopsAtTheDailyCap(t *testing.T) {
	s := newSweepWorld(taskmodel.PRDReviewFits, utc.Now().Add(-48*time.Hour))
	s.today = DailyLimit
	s.answers = []string{`{"verdict":"fits","reason":"x"}`}
	n, err := s.rechecker().Run(context.Background())
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Zero(t, s.asked)
}

func TestRecheck_ModelDownIsTriedAgainNextRun(t *testing.T) {
	s := newSweepWorld(taskmodel.PRDReviewFits, utc.Now().Add(-48*time.Hour))
	s.llmErr = assert.AnError
	_, err := s.rechecker().Run(context.Background())
	require.NoError(t, err, "one project failing does not fail the sweep")
	assert.Nil(t, s.t.PRDReview.Proposal)
	assert.Zero(t, s.used(), "the call that never happened gives its slot back")
}

func TestRecheck_TakesASlotPerSecondLook(t *testing.T) {
	s := newSweepWorld(taskmodel.PRDReviewFits, utc.Now().Add(-48*time.Hour))
	s.answers = []string{`{"verdict":"fits","reason":"x"}`}
	s.today = DailyLimit - 1
	n, err := s.rechecker().Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the last slot of the day is used by a second look")
	assert.Equal(t, DailyLimit, s.used())
}

func TestDigest_ListsWhatTheOwnerMustSeeAndNothingElse(t *testing.T) {
	now := utc.Now()
	mk := func(key string, r *taskmodel.PRDReview) *taskmodel.Task {
		return &taskmodel.Task{Key: key, Title: "Title of " + key, TenantID: "t1", PRDReview: r}
	}
	text := DigestText([]*taskmodel.Task{
		mk("DEMO-60", &taskmodel.PRDReview{State: taskmodel.PRDReviewAgainst, Reason: "against the goals", At: now}),
		mk("DEMO-61", &taskmodel.PRDReview{State: taskmodel.PRDReviewFits, At: now}),
		mk("DEMO-62", &taskmodel.PRDReview{State: taskmodel.PRDReviewFits, OwnerAsked: "you said so\n# heading", At: now}),
		mk("DEMO-63", &taskmodel.PRDReview{State: taskmodel.PRDReviewUnavailable, Reason: "model down", At: now}),
		mk("DEMO-64", &taskmodel.PRDReview{State: taskmodel.PRDReviewFits, At: now.Add(-72 * time.Hour),
			Proposal: &taskmodel.PRDProposal{State: taskmodel.PRDReviewNotNow, Reason: "later", At: now}}),
	}, now)
	for _, want := range []string{"DEMO-60", "against the goals", "DEMO-62", "you said so # heading", "DEMO-63", "DEMO-64", "would say not now", "2 fit"} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, text, "DEMO-61", "a fit that stayed is only counted")
	assert.NotContains(t, text, "\n# heading", "agent text cannot start a heading")

	assert.Empty(t, DigestText([]*taskmodel.Task{mk("DEMO-61", &taskmodel.PRDReview{State: taskmodel.PRDReviewFits, At: now})}, now))
}

func TestDigest_OneNoteForATenantWithActivity(t *testing.T) {
	s := newSweepWorld(taskmodel.PRDReviewAgainst, utc.Now())
	s.t.PRDReview.Reason = "off goal"
	d := &Digest{Store: s, Inbox: s, Log: s.reviewer().Log}
	n, err := d.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	require.Len(t, s.inbox, 1)
	for k, v := range s.inbox {
		assert.Contains(t, k, "review-digest-")
		assert.Contains(t, v, "off goal")
	}
}
