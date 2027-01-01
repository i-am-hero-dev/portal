package refresh_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/refresh"
	"iamhero.dev/internal/release/views"
	"iamhero.dev/pkg/utc"
)

// ofRuns is what is kept of a, the oldest step first.
func ofRuns(r *records, steps ...model.Step) []model.Step {
	r.stepsAt = steps
	return steps
}

// The answer about the tag was lost, but its run came. When the commit is to be
// deployed once more, the tag that is there has to go first.
func TestTag_AgainAfterARunWhoseTagWasNotConfirmed(t *testing.T) {
	r, gh := reviewed()
	hub := &refs{fail: "lost"}
	st := tagRead(t, &r, gh, hub, nil)
	require.True(t, st.Failed)
	st.At = st.At.Add(-3 * time.Hour)
	check := at(model.StepDeployCheck, "a", 2*time.Hour, false)

	// Its old tag is removed, the new one not taken: a failure of its own, told once.
	hub.fail = "after"
	before := utc.Now()
	_, saved := acting{kept: ofA(*st, check), tagger: taggerBy(t, hub.take)}.run(t, r, gh)
	require.Len(t, saved, 1)
	failed := saved[0]
	require.True(t, failed.Failed)
	assert.False(t, failed.At.Before(before), "the run of the old tag does not disprove it")
	assert.False(t, failed.SeenAt.Before(before))
	ofRuns(&r, check, failed)
	status, err := newSite(t, r).svc.Status(alice(), project, sha("a"))
	require.NoError(t, err)
	for i := range status.Steps {
		assert.Equal(t, status.Steps[i].Name == model.StepTag, status.Steps[i].Failed, status.Steps[i].Name)
	}
	_, saved = acting{kept: ofA(check, failed), tagger: taggerBy(t, hub.take)}.run(t, r, gh)
	assert.Empty(t, saved, "told once")

	hub.fail = ""
	_, saved = acting{kept: ofA(check, failed), tagger: taggerBy(t, hub.take)}.run(t, r, gh)
	assert.Equal(t, 2, hub.runs)
	require.Len(t, saved, 1)
	assert.False(t, saved[0].Failed)
}

// finished is a check run that GitHub told about, and what the service keeps of it.
func finished(t *testing.T, s *site, name, letter, conclusion string, when time.Time) []model.Step {
	t.Helper()
	if s.saved == nil {
		s.saved = &[]model.Step{}
		s.steps.EXPECT().Save(mock.Anything, mock.Anything).
			Run(func(_ context.Context, st *model.Step) { *s.saved = append(*s.saved, *st) }).Return(nil).Maybe()
	}
	before := len(*s.saved)
	run := &delivery.CheckRun{Repo: "Acme/App", Name: name, SHA: sha(letter), Conclusion: conclusion, URL: "https://github.com/acme/app/runs/" + letter, At: when}
	require.NoError(t, s.svc.CheckFinished(alice(), project, run))
	return (*s.saved)[before:]
}

// A run of the tag changes what an open Release card shows, a passed check of the
// code does not.
func TestTag_ItsRunsWakeTheOpenCard(t *testing.T) {
	r, gh := reviewed()
	r.line = read(t, r, gh)
	r.line.Heads = []string{sha("a")}
	s := newSite(t, r)
	told := 0
	s.cfg.Changed = func(context.Context, string, bson.ObjectID) { told++ }
	s.build("")
	for i, name := range []string{"deploy-check", "deploy", "tests"} {
		assert.Len(t, finished(t, s, name, "a", "success", utc.Now()), 1)
		assert.Equal(t, min(i+1, 2), told, name)
	}
}

// The waiter could not store that it put the tag, but the run came.
func TestTag_AgainAfterARunWhoseTagWasNotStored(t *testing.T) {
	r, gh := reviewed()
	steps := ofA(at(model.StepDeployCheck, "a", 2*time.Hour, false))
	_, saved := acting{kept: steps, tagger: tagger(t, "a", true, nil)}.run(t, r, gh) // the old tag goes first
	assert.Len(t, saved, 1)
}

// The answer about the tag was lost, its run came, and the check before the deploy
// failed: nothing is tried again, and the card says so.
func TestTag_LostAnswerThenAFailedCheckWaitsForAPerson(t *testing.T) {
	r, gh := reviewed()
	hub := &refs{fail: "lost"}
	st := tagRead(t, &r, gh, hub, nil)
	st.At = st.At.Add(-3 * time.Hour)
	r.line.Heads = []string{sha("a")}
	got := finished(t, newSite(t, r), "deploy-check", "a", "failure", utc.Now().Add(-2*time.Hour))
	require.Len(t, got, 1)
	check := got[0]
	check.SeenAt = check.At
	assert.Empty(t, finished(t, newSite(t, r), "deploy-check", "c", "success", utc.Now().Add(-time.Hour)), "c was never a head of main")
	hub.fail = ""
	_, saved := acting{kept: ofA(check, *st), tagger: noTagger(t)}.run(t, r, gh)
	assert.Empty(t, saved)
	assert.Equal(t, 1, hub.runs)

	link := "https://github.com/acme/app/tree/release/" + sha("a")
	r.tag = st
	ofRuns(&r, check, *st)
	status, err := newSite(t, r).svc.Status(alice(), project, sha("a"))
	require.NoError(t, err)
	said := make([]string, 0, len(status.Steps))
	for i := range status.Steps {
		said = append(said, fmt.Sprintf("%s %t %s", status.Steps[i].Name, status.Steps[i].Failed, status.Steps[i].URL))
	}
	assert.Contains(t, said, "release-tag false "+link)
	assert.Contains(t, said, "deploy-check true https://github.com/acme/app/runs/a")

	ofRuns(&r, check, *st)
	r.stepsAt[1].Failed, r.stepsAt[1].URL = true, "" // as stored, the card proves it anew
	var html strings.Builder
	require.NoError(t, views.Card(&views.CardView{ProjectID: project.Hex(), State: newSite(t, r).state()}).Render(alice(), &html))
	assert.NotContains(t, html.String(), "NOT TAGGED")
	assert.NotContains(t, html.String(), "tried again by itself")
	assert.Contains(t, html.String(), "failed, so nothing was deployed")
	assert.Contains(t, html.String(), `href="https://github.com/acme/app/runs/a"`)
	assert.Contains(t, html.String(), `id="release-tag" href="`+link+`"`)
}

// The waiter stops while it puts the tag.
func TestTag_CancelledMeanwhileIsStored(t *testing.T) {
	for failed, failure := range map[bool]error{true: context.Canceled, false: nil} {
		r, gh := reviewed()
		ctx, cancel := context.WithCancel(context.Background())
		m := releasemocks.NewTagger(t)
		m.EXPECT().TagRelease(mock.Anything, "alice", project, "acme/app", sha("a"), false).
			Run(func(context.Context, string, bson.ObjectID, string, string, bool) { cancel() }).Return(failure).Once()
		_, saved := acting{ctx: ctx, tagger: m}.run(t, r, gh)
		require.Error(t, ctx.Err())
		require.Len(t, saved, 1)
		assert.Equal(t, failed, saved[0].Failed)
	}
}

func TestMark_HasTheBranchRead(t *testing.T) {
	r, gh := reviewed()
	r.line = read(t, r, gh)
	s := newSite(t, r)
	s.adds(func(m *model.Mark) bool { return m.Kind == model.KindApproval })
	m, err := s.svc.Approve(alice(), project, sha("a"), "looked at it")
	require.NoError(t, err)
	s.has(*m)
	s.ends(*m, "", true) // nobody is named: a user
	_, err = s.svc.Clear(alice(), project, m.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/app", "acme/app"}, s.started)
}

func TestVerdicts_HaveTheBranchRead(t *testing.T) {
	all := releasemocks.NewAllLines(t)
	all.EXPECT().OfRepo(mock.Anything, "acme/app").Return([]model.Line{*lineAt("0")}, nil)
	var started []string
	v := &refresh.Verdicts{Repos: []string{"acme/app"}, Lines: all, Log: zap.NewNop(), Start: func(_ context.Context, repo string) error {
		started = append(started, repo)
		return nil
	}}
	lost := errors.New("redis is away")
	send := func(tenantID, topic, kind string) {
		e, err := eventmodel.NewEvent(topic, tenantID, "task", map[string]string{"type": kind})
		require.NoError(t, err)
		next := eventmocks.NewPublisher(t)
		next.EXPECT().Publish(mock.Anything, e).Return(lost).Once()
		require.ErrorIs(t, v.Publisher(next).Publish(context.Background(), e), lost)
	}
	send("alice", "task.comment.created", "note")
	send("alice", "task.updated", "review")
	send("carol", "task.comment.created", "review") // releases another repo
	assert.Empty(t, started)
	send("alice", "task.comment.created", "review")
	assert.Equal(t, []string{"acme/app"}, started)
}
