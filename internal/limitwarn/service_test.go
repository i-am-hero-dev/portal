package limitwarn

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/runner/model"
)

type fakeRunners struct{ rs []*model.Runner }

func (f fakeRunners) List(context.Context) ([]*model.Runner, error)    { return f.rs, nil }
func (f fakeRunners) ListAll(context.Context) ([]*model.Runner, error) { return f.rs, nil }

type fakeSamples struct {
	claudelimits.Storage
	by map[string][]claudelimits.Sample // by profile
}

func (f fakeSamples) History(_ context.Context, _ string, _ bson.ObjectID, profile string, _ time.Time) ([]claudelimits.Sample, error) {
	return f.by[profile], nil
}

// memPushes is a PushStore in memory with switches to make writes fail.
type memPushes struct {
	m             map[string]PushState
	failMarkSent  bool
	failedMarkers int
}

func (p *memPushes) k(s *PushState) string { return s.TenantID + "/" + s.RunnerID + "/" + s.Profile }

func (p *memPushes) Get(_ context.Context, t, r, pr string) (*PushState, error) {
	if s, ok := p.m[t+"/"+r+"/"+pr]; ok {
		return &s, nil
	}
	return nil, nil
}

func (p *memPushes) Claim(_ context.Context, prev, next *PushState) (bool, error) {
	cur, has := p.m[p.k(next)]
	if (prev == nil) == has || (has && cur.Token != prev.Token) {
		return false, nil
	}
	p.m[p.k(next)] = *next
	return true, nil
}

func (p *memPushes) MarkSent(_ context.Context, c *PushState) error {
	if p.failMarkSent {
		p.failedMarkers++
		return errors.New("database unavailable")
	}
	if cur, ok := p.m[p.k(c)]; !ok || cur.Token != c.Token || cur.State != StateSending {
		return nil // not the claim this sender holds
	}
	marked := *c
	marked.State = StateSent
	p.m[p.k(c)] = marked
	return nil
}

func (p *memPushes) Release(_ context.Context, prev, c *PushState) error {
	if cur, ok := p.m[p.k(c)]; !ok || cur.Token != c.Token || cur.State != StateSending {
		return nil // the record is no longer this sender's claim
	}
	if prev == nil {
		delete(p.m, p.k(c))
		return nil
	}
	p.m[p.k(c)] = *prev
	return nil
}

func (p *memPushes) EnsureIndexes(context.Context) error { return nil }

type fakeOwners struct{}

func (fakeOwners) OwnerOf(context.Context, string) (string, error) { return "owner-1", nil }

type fakePush struct {
	on   bool
	fail bool
	sent []service.Payload
	to   []string
}

func (f *fakePush) Enabled() bool { return f.on }
func (f *fakePush) NotifyUser(_ context.Context, u string, p service.Payload) error {
	if f.fail {
		return errors.New("push service down")
	}
	f.to, f.sent = append(f.to, u), append(f.sent, p)
	return nil
}

// burn builds samples at a steady rate per hour over the first 72 hours of the window.
func burn(perHour float64, reset time.Time) []claudelimits.Sample {
	var ss []claudelimits.Sample
	for h := 0; h <= 72; h++ {
		ss = append(ss, sample(reset.Add(-7*24*time.Hour).Add(time.Duration(h)*time.Hour), float64(h)*perHour, reset))
	}
	return ss
}

func newSvc(t *testing.T, samples map[string][]claudelimits.Sample, now time.Time) (*Service, *fakePush) {
	t.Helper()
	r := &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant-1", Name: "mac", Status: model.Status{Profiles: []model.Profile{
		{Name: "work", Exists: true}, {Name: "calm", Exists: true}, {Name: "gone", Exists: false},
	}}}
	fp := &fakePush{on: true}
	return &Service{
		Runners: fakeRunners{[]*model.Runner{r}}, All: fakeRunners{[]*model.Runner{r}}, Samples: fakeSamples{by: samples}, Pushes: &memPushes{m: map[string]PushState{}},
		Owners: fakeOwners{}, Push: fp, Log: zap.NewNop(), Now: func() time.Time { return now },
	}, fp
}

// A warning exists only for the profile that will run out; a profile whose
// folder is gone is not forecast; the push goes to the tenant's owner, once.
func TestSweep_PushesOncePerProfilePerWindow(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	now := t0.Add(72 * time.Hour)
	s, fp := newSvc(t, map[string][]claudelimits.Sample{"work": burn(60.0/72, reset), "calm": burn(0.1, reset), "gone": burn(5, reset)}, now)

	n, err := s.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"owner-1"}, fp.to)
	require.Contains(t, fp.sent[0].Body, "mac: work weekly limit may run out")
	require.Contains(t, fp.sent[0].Body, "(estimate)")
	require.Equal(t, "/settings/runners", fp.sent[0].URL)

	n, err = s.Sweep(context.Background())
	require.NoError(t, err)
	require.Zero(t, n, "the same estimate is not pushed again")

	ws, err := s.ForTenant(context.Background())
	require.NoError(t, err)
	require.Len(t, ws, 1)
	require.Equal(t, "work", ws[0].Profile)
	require.Equal(t, "mac", ws[0].Runner)
}

// With push off nothing is sent and nothing is recorded, so the first sweep
// after it is turned on still pushes.
func TestSweep_PushOffRecordsNothing(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	s, fp := newSvc(t, map[string][]claudelimits.Sample{"work": burn(60.0/72, reset)}, t0.Add(72*time.Hour))
	fp.on = false
	n, err := s.Sweep(context.Background())
	require.NoError(t, err)
	require.Zero(t, n)
	fp.on = true
	n, err = s.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
}

// The send worked but recording it failed: the claim was written before the
// send, so the next sweeps do not push again (at most once per window).
func TestSweep_SaveAfterSendFailsDoesNotRepeatThePush(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	s, fp := newSvc(t, map[string][]claudelimits.Sample{"work": burn(60.0/72, reset)}, t0.Add(72*time.Hour))
	pushes := s.Pushes.(*memPushes)
	pushes.failMarkSent = true

	n, err := s.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, 1, pushes.failedMarkers, "the mark after the send did fail")

	for i := 0; i < 3; i++ {
		n, err = s.Sweep(context.Background())
		require.NoError(t, err)
		require.Zero(t, n, "no second push, though the record never reached sent")
	}
	require.Len(t, fp.sent, 1)
}

// A push that fails gives the claim back: the next sweep tries again, and once
// it goes out it is not repeated.
func TestSweep_FailedPushReleasesTheClaimAndRetries(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	s, fp := newSvc(t, map[string][]claudelimits.Sample{"work": burn(60.0/72, reset)}, t0.Add(72*time.Hour))
	fp.fail = true
	n, err := s.Sweep(context.Background())
	require.NoError(t, err, "a failing profile is logged, the sweep goes on")
	require.Zero(t, n)
	require.Empty(t, s.Pushes.(*memPushes).m, "the claim was released")

	fp.fail = false
	n, err = s.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = s.Sweep(context.Background())
	require.NoError(t, err)
	require.Zero(t, n)
	require.Equal(t, StateSent, onlyRecord(t, s).State)
}

// A failed push after an earlier push (the estimate moved 13 hours earlier)
// puts the earlier record back instead of losing it.
func TestSweep_FailedResendRestoresTheEarlierRecord(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	s, fp := newSvc(t, map[string][]claudelimits.Sample{"work": burn(60.0/72, reset)}, t0.Add(72*time.Hour))
	pushes := s.Pushes.(*memPushes)
	earlier := PushState{State: StateSent, TenantID: "tenant-1", RunnerID: s.All.(fakeRunners).rs[0].ID.Hex(), Profile: "work",
		ResetsAt: reset, RunsOutAt: t0.Add(140 * time.Hour), PushedAt: t0.Add(48 * time.Hour), Token: "earlier"}
	pushes.m[pushes.k(&earlier)] = earlier // pushed with a run-out at hour 140; the estimate is now hour 120
	fp.fail = true
	n, err := s.Sweep(context.Background())
	require.NoError(t, err)
	require.Zero(t, n)
	require.Equal(t, earlier, onlyRecord(t, s))
	fp.fail = false
	n, err = s.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n, "the resend was due, and goes out once the push works")
}

func onlyRecord(t *testing.T, s *Service) PushState {
	t.Helper()
	m := s.Pushes.(*memPushes).m
	require.Len(t, m, 1)
	for k := range m {
		return m[k]
	}
	return PushState{}
}

// Two claims in the same millisecond have different tokens: the old sender's
// release and mark touch only its own claim, never the newer one.
func TestPushStore_ClaimsInTheSameMillisecondAreToldApartByToken(t *testing.T) {
	p := &memPushes{m: map[string]PushState{}}
	at := t0.Add(72 * time.Hour)
	a := &PushState{Token: "a", State: StateSending, TenantID: "t", RunnerID: "r", Profile: "work", PushedAt: at, RunsOutAt: t0.Add(150 * time.Hour)}
	b := &PushState{Token: "b", State: StateSending, TenantID: "t", RunnerID: "r", Profile: "work", PushedAt: at, RunsOutAt: t0.Add(100 * time.Hour)}
	ctx := context.Background()
	won, _ := p.Claim(ctx, nil, a)
	require.True(t, won)
	won, _ = p.Claim(ctx, a, b)
	require.True(t, won, "the second claim replaces the first")
	require.NoError(t, p.Release(ctx, nil, a)) // the old sender's push failed late
	require.NoError(t, p.MarkSent(ctx, a))
	require.Equal(t, "b", onlyRecordOf(t, p).Token, "the newer claim is untouched")
	require.Equal(t, StateSending, onlyRecordOf(t, p).State)
}

func onlyRecordOf(t *testing.T, p *memPushes) PushState {
	t.Helper()
	require.Len(t, p.m, 1)
	for k := range p.m {
		return p.m[k]
	}
	return PushState{}
}

// A record left by a version without tokens does not block pushes: a resend
// that is due is claimed and pushed over it, and the new record has a token.
func TestSweep_LegacyRecordWithoutTokenIsReplaced(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	s, fp := newSvc(t, map[string][]claudelimits.Sample{"work": burn(60.0/72, reset)}, t0.Add(72*time.Hour))
	pushes := s.Pushes.(*memPushes)
	legacy := PushState{State: StateSent, TenantID: "tenant-1", RunnerID: s.All.(fakeRunners).rs[0].ID.Hex(), Profile: "work",
		ResetsAt: reset, RunsOutAt: t0.Add(140 * time.Hour), PushedAt: t0.Add(48 * time.Hour)} // no Token
	pushes.m[pushes.k(&legacy)] = legacy
	n, err := s.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Len(t, fp.sent, 1)
	require.NotEmpty(t, onlyRecord(t, s).Token)
}
