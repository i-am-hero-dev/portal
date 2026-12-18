package devicelogin

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/audit"
	"iamhero.dev/pkg/errx"
)

const (
	chromeMac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0 Safari/537.36"
	homeIP    = "203.0.113.7"
)

func newTestService(t *testing.T) (*Service, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	return New(NewStore(rdb), NewLimiter(rdb), audit.NewNoOpService()), mr
}

func ownerGrant(days int) *Grant {
	return &Grant{ApproverID: "u1", AllAreas: true, Days: days, KnownAreas: []string{"Work", "Home"}}
}

func TestStart_StoresRequestWithTTLAndHashedDeviceCode(t *testing.T) {
	svc, mr := newTestService(t)
	code, req, err := svc.Start(context.Background(), chromeMac, homeIP)
	require.NoError(t, err)

	require.Len(t, req.UserCode, UserCodeLen)
	require.True(t, ValidLookupID(req.LookupID))
	require.Equal(t, hashCode(code), req.DeviceHash)
	require.NotEqual(t, code, req.DeviceHash)
	require.Equal(t, RequestTTL, mr.TTL(keyReq+req.LookupID), "request lives exactly the ttl")
	require.Equal(t, RequestTTL, mr.TTL(keyCode+req.UserCode))
	require.Equal(t, RequestTTL, mr.TTL(keyDev+req.DeviceHash))
	raw, err := mr.Get(keyReq + req.LookupID)
	require.NoError(t, err)
	require.NotContains(t, raw, code, "the secret device code is never stored")
}

func TestRequest_ExpiresAfterTTL(t *testing.T) {
	svc, mr := newTestService(t)
	code, req, err := svc.Start(context.Background(), chromeMac, homeIP)
	require.NoError(t, err)

	mr.FastForward(RequestTTL + time.Second)

	_, err = svc.Pending(context.Background(), homeIP, req.LookupID)
	require.ErrorIs(t, err, ErrNotFound)
	out, _, err := svc.Poll(context.Background(), code)
	require.NoError(t, err)
	require.Equal(t, OutcomeExpired, out)
}

func TestApprove_PollCollectsOnce(t *testing.T) {
	svc, mr := newTestService(t)
	ctx := context.Background()
	code, req, err := svc.Start(ctx, chromeMac, homeIP)
	require.NoError(t, err)

	out, _, err := svc.Poll(ctx, code)
	require.NoError(t, err)
	require.Equal(t, OutcomePending, out)

	_, err = svc.Approve(ctx, req.LookupID, &Grant{ApproverID: "u1", Areas: []string{"work"}, KnownAreas: []string{"Work", "Home"}, Days: 7})
	require.NoError(t, err)
	require.False(t, mr.Exists(keyCode+req.UserCode), "the user code is dead once decided")

	out, got, err := svc.Poll(ctx, code)
	require.NoError(t, err)
	require.Equal(t, OutcomeApproved, out)
	require.Equal(t, "u1", got.UserID)
	require.Equal(t, []string{"Work"}, got.Areas, "area spelled as projects spell it")
	require.Equal(t, 7*24*time.Hour, lifetime(got))

	out, _, err = svc.Poll(ctx, code)
	require.NoError(t, err)
	require.Equal(t, OutcomeExpired, out, "single use: the second poll gets nothing")
	require.False(t, mr.Exists(keyReq+req.LookupID))
	require.False(t, mr.Exists(keyDev+req.DeviceHash))
}

func TestPoll_OnlyTheCookieHolderCompletes(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	code, req, err := svc.Start(ctx, chromeMac, homeIP)
	require.NoError(t, err)
	_, err = svc.Approve(ctx, req.LookupID, ownerGrant(1))
	require.NoError(t, err)

	// The lookup id (it is in the QR code) and the user code (on the screen)
	// are not credentials; neither collects the session.
	for _, guess := range []string{"", req.LookupID, req.UserCode, "wrong-device-code"} {
		out, got, pollErr := svc.Poll(ctx, guess)
		require.NoError(t, pollErr)
		require.Equal(t, OutcomeExpired, out, "guess %q", guess)
		require.Nil(t, got)
	}
	out, _, err := svc.Poll(ctx, code)
	require.NoError(t, err)
	require.Equal(t, OutcomeApproved, out, "the real cookie still works after the wrong tries")
}

func TestDeny_PollReportsDeniedOnceAndDeletes(t *testing.T) {
	svc, mr := newTestService(t)
	ctx := context.Background()
	code, req, err := svc.Start(ctx, chromeMac, homeIP)
	require.NoError(t, err)

	_, err = svc.Deny(ctx, req.LookupID, "u1")
	require.NoError(t, err)
	require.False(t, mr.Exists(keyCode+req.UserCode))
	_, err = svc.Pending(ctx, homeIP, req.LookupID)
	require.ErrorIs(t, err, ErrNotFound, "a denied request cannot be approved afterwards")
	_, err = svc.Approve(ctx, req.LookupID, ownerGrant(1))
	require.ErrorIs(t, err, ErrNotFound)

	out, _, err := svc.Poll(ctx, code)
	require.NoError(t, err)
	require.Equal(t, OutcomeDenied, out)
	out, _, err = svc.Poll(ctx, code)
	require.NoError(t, err)
	require.Equal(t, OutcomeExpired, out)
	require.False(t, mr.Exists(keyReq+req.LookupID))
	require.False(t, mr.Exists(keyDev+req.DeviceHash))
}

func TestDecide_OnlyOneOfTwoWins(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	_, req, err := svc.Start(ctx, chromeMac, homeIP)
	require.NoError(t, err)
	_, err = svc.Approve(ctx, req.LookupID, ownerGrant(1))
	require.NoError(t, err)
	_, err = svc.Approve(ctx, req.LookupID, ownerGrant(30))
	require.ErrorIs(t, err, ErrNotFound)
	_, err = svc.Deny(ctx, req.LookupID, "u1")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestApprove_RejectsBadChoices(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	_, req, err := svc.Start(ctx, chromeMac, homeIP)
	require.NoError(t, err)

	cases := map[string]*Grant{
		"length not offered":   {ApproverID: "u1", AllAreas: true, Days: 3},
		"only with no areas":   {ApproverID: "u1", Days: 7, KnownAreas: []string{"Work"}},
		"area that is unknown": {ApproverID: "u1", Areas: []string{"Secret"}, Days: 7, KnownAreas: []string{"Work"}},
	}
	for name, g := range cases {
		_, apErr := svc.Approve(ctx, req.LookupID, g)
		var de *errx.Error
		require.ErrorAs(t, apErr, &de, name)
		require.Equal(t, errx.KindValidation, de.Kind(), name)
	}
	// A rejected choice leaves the request open for a corrected try.
	_, err = svc.Pending(ctx, homeIP, req.LookupID)
	require.NoError(t, err)
}

func TestApprove_LimitedApproverCannotWiden(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	_, req, err := svc.Start(ctx, chromeMac, homeIP)
	require.NoError(t, err)
	limited := &Grant{ApproverID: "u1", ApproverAreas: []string{"Work"}, KnownAreas: []string{"Work", "Home"}, Days: 7}

	all := *limited
	all.AllAreas = true
	_, err = svc.Approve(ctx, req.LookupID, &all)
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindForbidden, de.Kind(), "a limited sign-in cannot approve all areas")

	other := *limited
	other.Areas = []string{"Work", "Home"}
	_, err = svc.Approve(ctx, req.LookupID, &other)
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindForbidden, de.Kind(), "nor an area it does not have")

	subset := *limited
	subset.Areas = []string{"work"}
	_, err = svc.Approve(ctx, req.LookupID, &subset)
	require.NoError(t, err, "a subset of its own areas is fine")
}

func TestApprove_CannotOutliveApprover(t *testing.T) {
	g := &Grant{ApproverID: "u1", ApproverAreas: []string{"Work"}, KnownAreas: []string{"Work"}, Areas: []string{"Work"}, Days: 30}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	g.ApproverExpires = now.Add(36 * time.Hour)
	_, life, err := g.resolve(now)
	require.NoError(t, err)
	require.Equal(t, 36*time.Hour, life)

	g.ApproverExpires = now.Add(-time.Minute)
	_, _, err = g.resolve(now)
	require.Error(t, err)
}
