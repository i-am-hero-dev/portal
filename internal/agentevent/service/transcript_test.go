package service_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

var t0 = time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

// clock is a settable time source shared by the event and transcript services.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func ti(min int) string { return t0.Add(time.Duration(min) * time.Minute).Format(time.RFC3339) }

type rig struct {
	ctx    context.Context
	clk    *clock
	events *service.Service
	tr     *service.TranscriptService
	ivs    *memIntervals
	store  *memTranscripts
	a, b   *taskmodel.Task
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		ctx: tenant.Set(context.Background(), "u1"), clk: &clock{now: t0}, ivs: &memIntervals{}, store: newMemTranscripts(),
		a: &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", ProjectID: bson.NewObjectID()},
		b: &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-2", ProjectID: bson.NewObjectID()},
	}
	tasks := areaTasks{map[string]*taskmodel.Task{r.a.Key: r.a, r.b.Key: r.b}}
	var err error
	r.events, err = service.New(service.Config{Storage: newMemStore(), Tasks: tasks, Intervals: r.ivs, Logger: zap.NewNop(), Clock: r.clk.Now})
	require.NoError(t, err)
	r.tr, err = service.NewTranscriptService(service.TranscriptConfig{
		Transcripts: r.store, Intervals: r.ivs, Tasks: tasks, Logger: zap.NewNop(), Clock: r.clk.Now,
	})
	require.NoError(t, err)
	return r
}

// at moves the clock to minute m and ingests one hook event.
func (r *rig) at(t *testing.T, m int, p map[string]any) {
	t.Helper()
	r.clk.now = t0.Add(time.Duration(m) * time.Minute)
	ingest(r.ctx, t, r.events, p)
}

func (r *rig) save(t *testing.T, turns ...model.TurnInput) *agentevent.TranscriptResult {
	t.Helper()
	res, err := r.tr.Save(r.ctx, &model.TranscriptInput{SessionID: "s1", Turns: turns}, "mac")
	require.NoError(t, err)
	return res
}

func user(min int, text string) model.TurnInput {
	return model.TurnInput{At: ti(min), Role: "user", Text: text}
}

func texts(p *model.TurnsPage) []string {
	out := make([]string, 0, len(p.Turns))
	for _, tn := range p.Turns {
		out = append(out, tn.Text)
	}
	return out
}

func TestTranscript_SessionOnTwoTasksSplitsTurnsByInterval(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.at(t, 10, hook("PostToolUse", model.ToolReleaseTask, "HERO-1"))
	r.at(t, 12, hook("PostToolUse", model.ToolClaimTask, "HERO-2"))
	r.at(t, 30, hook("SessionEnd", "", ""))
	r.save(t, user(1, "a1"), user(5, "a2"), user(11, "between"), user(13, "b1"), user(20, "b2"), user(45, "after end"))

	page := func(q model.TurnsQuery) *model.TurnsPage {
		q.SessionID = "s1"
		p, err := r.tr.Turns(r.ctx, &q)
		require.NoError(t, err)
		return p
	}
	assert.Equal(t, []string{"a1", "a2"}, texts(page(model.TurnsQuery{TaskID: &r.a.ID})))
	assert.Equal(t, []string{"b1", "b2"}, texts(page(model.TurnsQuery{TaskKey: "HERO-2"})))
	whole := page(model.TurnsQuery{TaskID: &r.a.ID, Whole: true})
	assert.Equal(t, 6, whole.Total, "the whole-session toggle shows every turn")

	list, err := r.tr.SessionsForTask(r.ctx, r.b.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, 2, list[0].Turns)
	assert.Equal(t, 6, list[0].TotalTurns)
}

func TestTranscript_ClaimWithoutReleaseClosesPreviousTask(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.at(t, 10, hook("PostToolUse", model.ToolClaimTask, "HERO-2"))
	r.save(t, user(5, "a"), user(15, "b"))
	p, err := r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "s1", TaskID: &r.a.ID})
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, texts(p), "the second claim ends the first interval")
}

func TestTranscript_ClaimTurnIsInsideTheInterval(t *testing.T) {
	r := newRig(t)
	// The assistant turn that calls claim_task is stamped just before the hook event.
	r.at(t, 10, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.save(t, model.TurnInput{At: t0.Add(10*time.Minute - 2*time.Second).Format(time.RFC3339), Role: "tool", Tool: "mcp__iamhero__claim_task", Input: `{}`},
		user(5, "earlier"))
	p, err := r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "s1", TaskID: &r.a.ID})
	require.NoError(t, err)
	require.Len(t, p.Turns, 1)
	assert.Equal(t, "mcp__iamhero__claim_task", p.Turns[0].Tool)
}

func TestTranscript_Retention(t *testing.T) {
	r := newRig(t)
	res := r.save(t, user(1, "unlinked"))
	assert.False(t, res.Linked)
	exp := r.store.docs["s1"].ExpireAt
	require.NotNil(t, exp, "a session no task claimed expires")
	assert.Equal(t, t0.Add(time.Minute).Add(model.RawRetention), *exp, "lastAt + 30 days")

	r.at(t, 2, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	res = r.save(t, user(1, "unlinked"), user(3, "linked"))
	assert.True(t, res.Linked)
	assert.Nil(t, r.store.docs["s1"].ExpireAt, "once the session has an interval the transcript is kept")
}

func TestTranscript_SaveIsIdempotentAndIgnoresOlderUploads(t *testing.T) {
	r := newRig(t)
	r.save(t, user(1, "one"), user(2, "two"))
	r.save(t, user(1, "one"), user(2, "two"))
	assert.Len(t, r.store.docs, 1)
	r.save(t, user(1, "one"), user(2, "two"), user(3, "three"))
	assert.Len(t, r.store.docs["s1"].Turns, 3)
	r.save(t, user(1, "one")) // a late, older upload
	assert.Len(t, r.store.docs["s1"].Turns, 3, "an older upload does not roll the record back")
}

func TestTranscript_AccessIsThroughVisibleTasks(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.save(t, user(1, "secret work"))

	// A task the session never worked on does not open the transcript.
	_, err := r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "s1", TaskID: &r.b.ID})
	assertKind(t, err, errx.KindNotFound)
	_, err = r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "nope", TaskID: &r.a.ID})
	assertKind(t, err, errx.KindNotFound)

	// Without a task, one visible task of the session is enough...
	p, err := r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "s1"})
	require.NoError(t, err)
	assert.Equal(t, 1, p.Total)
	// ...and a token whose areas exclude the session's tasks sees nothing.
	_, err = r.tr.Turns(scopedTo(r.ctx, r.b.ProjectID), &model.TurnsQuery{SessionID: "s1"})
	assertKind(t, err, errx.KindNotFound)
	_, err = r.tr.Turns(scopedTo(r.ctx, r.b.ProjectID), &model.TurnsQuery{SessionID: "s1", TaskKey: "HERO-1"})
	assertKind(t, err, errx.KindNotFound)
}

func TestTranscript_Paging(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	var turns []model.TurnInput
	for i := 1; i <= 7; i++ {
		turns = append(turns, user(i, fmt.Sprintf("m%d", i)))
	}
	r.save(t, turns...)
	p, err := r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "s1", TaskID: &r.a.ID, Limit: 3})
	require.NoError(t, err)
	assert.Equal(t, []string{"m1", "m2", "m3"}, texts(p))
	assert.Equal(t, 3, p.Next)
	p, err = r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "s1", TaskID: &r.a.ID, Limit: 3, Offset: 6})
	require.NoError(t, err)
	assert.Equal(t, []string{"m7"}, texts(p))
	assert.Zero(t, p.Next, "last page")
}

func TestTranscript_SaveRejectsEmpty(t *testing.T) {
	r := newRig(t)
	_, err := r.tr.Save(r.ctx, &model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{{Role: "system", Text: "x"}}}, "")
	assertKind(t, err, errx.KindValidation)
	_, err = r.tr.Save(r.ctx, &model.TranscriptInput{Turns: []model.TurnInput{user(1, "x")}}, "")
	assertKind(t, err, errx.KindValidation)
	assert.Empty(t, r.store.docs, "nothing is stored for a rejected upload")
}

func TestTranscriptConfig_Validate(t *testing.T) {
	_, err := service.NewTranscriptService(service.TranscriptConfig{})
	assert.Error(t, err)
}

// A session bound to the task that has not uploaded a transcript is still
// listed, marked as having none, so the owner can open it; once its transcript
// arrives it is the same row with turns, not a second one.
func TestTranscript_BoundSessionWithoutTranscriptIsListed(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	// the hook's session row, as the sessions store holds it
	r.store.sessions["s1"] = &model.Session{TenantID: tenant.Get(r.ctx), SessionID: "s1", TaskID: &r.a.ID, TaskKey: "HERO-1", Machine: "mac", CreatedAt: t0, LastEventAt: t0}
	list, err := r.tr.SessionsForTask(r.ctx, r.a.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.True(t, list[0].NoTranscript)
	assert.Equal(t, "s1", list[0].SessionID)
	assert.Zero(t, list[0].TotalTurns)

	list, err = r.tr.SessionsForTask(actor.WithOwner(r.ctx, "bob"), r.a.ID)
	require.NoError(t, err)
	assert.Empty(t, list, "another member's session is not listed")

	r.save(t, user(1, "hello"))
	list, err = r.tr.SessionsForTask(r.ctx, r.a.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.False(t, list[0].NoTranscript)
	assert.Equal(t, 1, list[0].TotalTurns)
}
