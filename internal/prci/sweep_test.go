package prci

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	prcimocks "iamhero.dev/internal/prci/mocks"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ask marks the pull request as the webhook does, ago before now.
func (w *world) ask(ago time.Duration) bson.ObjectID {
	id := bson.NewObjectID()
	w.rec.AskResult("acme/app", sha("b"), model.CIDue{ID: id, At: utc.Now().Add(-ago)})
	return id
}

func (w *world) due() *model.CIDue { return w.rec.PRs[0].CIDue }

// passes is a Temporal that runs a read at once, or is away.
type passes struct {
	w    *world
	run  func(commit string) error
	away error
}

// due answers with the record as it is, of any tenant.
func (p *passes) due() *prcimocks.DueRecords {
	p.w.t.Helper()
	due := prcimocks.NewDueRecords(p.w.t)
	due.EXPECT().CIDueAnywhere(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, from, to time.Time) ([]model.Delivery, error) {
		assert.Equal(p.w.t, giveUp-dueFor, to.Sub(from))
		d := copyOf(p.w.t, p.w.rec)
		d.TenantID = "acme"
		return []model.Delivery{*d}, nil
	})
	return due
}

func (p *passes) Read(ctx context.Context, _ bson.ObjectID, _, commit string) error {
	if p.away != nil {
		return p.away
	}
	if tenant.Get(ctx) != "acme" {
		return errors.New("another tenant")
	}
	return p.run(commit)
}

// The start for the green run of a check that was red fails, and no other event comes.
func TestSweep_AReadThatWasNotStarted(t *testing.T) {
	w, run := newWorld(t)
	w.at[sha("b")] = result(1, noon, false)
	w.stores(nil)
	require.NoError(t, run(sha("b")))
	w.at[sha("b")] = result(2, noon.Add(time.Hour), true)
	w.ask(3 * time.Minute)

	p := &passes{w: w, run: run, away: errors.New("no Temporal")}
	s := &Sweep{Records: p.due(), Reads: p}
	require.ErrorIs(t, s.Run(t.Context()), p.away)
	require.False(t, w.ci().Passed)
	require.NotNil(t, w.due(), "it stays due")

	p.away = nil
	w.stores(nil)
	require.NoError(t, s.Run(t.Context()))
	assert.True(t, w.ci().Passed)
	assert.Nil(t, w.due())
	asked := w.asked
	require.NoError(t, s.Run(t.Context()))
	assert.Equal(t, asked, w.asked, "it is read once")
}

func TestSweep_WhichMarks(t *testing.T) {
	for name, tc := range map[string]struct {
		ago  time.Duration
		read bool
	}{
		"its own read may still run": {dueFor - time.Minute, false},
		"due":                        {dueFor + time.Minute, true},
		"nearly given up":            {giveUp - time.Hour, true},
		"given up":                   {giveUp + time.Hour, false},
	} {
		w, run := newWorld(t)
		w.ask(tc.ago)
		if tc.read {
			w.stores(nil) // that the mark is answered
		}
		p := &passes{w: w, run: run}
		require.NoError(t, (&Sweep{Records: p.due(), Reads: p}).Run(t.Context()), name)
		assert.Equal(t, tc.read, w.asked == 1, name)
	}
}

// during has an event come while GitHub is asked.
type during struct {
	*world
	event func()
}

func (d *during) Result(ctx context.Context, tenantID, repo, commit string) (*model.CIResult, error) {
	d.event()
	return d.world.Result(ctx, tenantID, repo, commit)
}

func TestRead_AnEventWhileGitHubIsAsked(t *testing.T) {
	w, _ := newWorld(t)
	w.at[sha("b")] = result(1, noon, false)
	w.ask(settle)
	w.stores(nil)
	var second bson.ObjectID
	a := &Activity{GitHub: &during{w, func() { second = w.ask(settle) }}, Records: w.store}
	require.NoError(t, a.Run(t.Context(), Input{TenantID: "acme", TaskID: w.rec.TaskID.Hex(), Repo: "acme/app", SHA: sha("b")}))
	require.NotNil(t, w.ci())
	require.NotNil(t, w.due(), "the read answers only what was asked before it")
	assert.Equal(t, second, w.due().ID)
}

func TestRead_WhenItIsDone(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		ago  time.Duration
		done bool
	}{
		"nothing passed or failed": {nil, settle, true},
		"no access":                {delivery.ErrNoAccess, settle, true},
		"a bad file":               {&prpolicy.CIError{Why: errors.New("no label")}, settle, true},
		"GitHub is away":           {errors.New("502"), settle, false},
		"the event is too new":     {nil, settle / 2, false},
	} {
		w, run := newWorld(t)
		w.err = tc.err
		w.ask(tc.ago)
		if tc.done {
			w.stores(nil)
		}
		err := run(sha("b"))
		assert.Equal(t, tc.err == nil, err == nil, name)
		assert.Equal(t, tc.done, w.due() == nil, name)
		assert.Zero(t, w.told, name)
	}
}

func TestRead_TheAnswerOfTheSaveThatEndsItIsLost(t *testing.T) {
	w, run := newWorld(t)
	w.at[sha("b")] = result(1, noon, true)
	w.stores(errors.New("no answer"))
	w.ask(settle)
	require.Error(t, run(sha("b")))
	require.NoError(t, run(sha("b")))
	assert.Nil(t, w.due())
	assert.Equal(t, 1, w.saves)
}

// The first read comes before GitHub lists the green run, and the second one never gets
// through: the old red result does not stay.
func TestSweep_GitHubListsTheRunLateAndGoesAway(t *testing.T) {
	w, run := newWorld(t)
	w.at[sha("b")] = result(1, noon, false)
	w.ask(0)
	w.stores(nil)
	require.NoError(t, run(sha("b")))
	require.NotNil(t, w.due())
	w.err = errors.New("502")
	require.Error(t, run(sha("b")))

	w.err, w.at[sha("b")] = nil, result(2, noon.Add(time.Hour), true)
	w.rec.PRs[0].CIDue.At = utc.Now().Add(-3 * time.Minute)
	w.stores(nil)
	p := &passes{w: w, run: run}
	require.NoError(t, (&Sweep{Records: p.due(), Reads: p}).Run(t.Context()))
	assert.True(t, w.ci().Passed)
	assert.Nil(t, w.due())
}
