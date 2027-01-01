package handlers_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

func TestWebApproval_PhoneAnswerReachesTheRunnerAndTheAudit(t *testing.T) {
	a := newApprovalEnv(t)
	got := a.keepsDecisions()
	h := strings.Repeat("a", 64)
	a.ask(t, h, "req-1", "Bash", `{"command":"make <b>all</b>"}`)
	page := a.page(t)
	require.Contains(t, page, "1 waiting for you")
	require.Contains(t, page, "make &lt;b&gt;all&lt;/b&gt;")
	require.Contains(t, page, `id="allow-`)

	code, body := a.click(t, "alice", h, proto.Allow, 1)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "Waiting for the runner")
	require.Contains(t, body, "Safari on iOS")

	require.Len(t, *got, 1)
	rec := (*got)[0]
	require.Equal(t, []string{h, "alice", model.ApprovedOnWeb, "Safari on iOS", "Bash", proto.Allow}, []string{rec.Handle, rec.ActorID, rec.Via, rec.Device, rec.Tool, rec.Decision})
	require.NotEmpty(t, rec.IP)
	require.WithinDuration(t, utc.Now(), rec.At, time.Minute)
	require.Len(t, a.audits, 1)
	require.Equal(t, []string{"session_approval", "alice", "alice"}, []string{a.audits[0].ObjectResource, a.audits[0].UserID, a.tenants[0]})

	q := []model.SessionApproval{{Handle: strings.Repeat("9", 64), Request: "req-1", Tool: "Bash"}}
	a.set(t, bson.E{Key: "state", Value: model.RunOffline}, bson.E{Key: "sessionApprovals.pending", Value: q})
	page = a.page(t)
	require.Contains(t, page, "The runner is offline.")
	require.NotContains(t, page, `id="allow-`)
	a.set(t, bson.E{Key: "state", Value: model.RunRunning})

	next := a.pending(t, proto.SessionApproval{Handle: h, Request: "req-1", Tool: "Bash"})
	require.Len(t, next.Pending, 1)
	require.Equal(t, proto.Allow, next.Pending[0].Decision, "the next sync brings it to the runner")
	a.pending(t) // the runner passed it on
	page = a.page(t)
	require.Contains(t, page, "none waiting")
	require.Contains(t, page, "Decisions · 1")
}

// Which of two devices wins is decided by the store; the other one is told.
func TestWebApproval_TwoDevicesOneDecision(t *testing.T) {
	a := newApprovalEnv(t)
	got := a.keepsDecisions()
	h := strings.Repeat("b", 64)
	a.ask(t, h, "req-2", "Bash", `{"command":"ls"}`)
	_, first := a.click(t, "alice", h, proto.Allow, 1)
	require.NotContains(t, first, "already answered")
	_, second := a.click(t, "alice", h, proto.Deny, 1)
	require.Contains(t, second, "already answered: allow")
	require.Len(t, *got, 2, "each click goes to the store")
	require.Equal(t, []string{proto.Allow, proto.Deny}, []string{(*got)[0].Decision, (*got)[1].Decision})
}

// The store takes no answer but the one of the lease that moved on: all other
// clicks here are stopped before it.
func TestWebApproval_RefusedAtDispatch(t *testing.T) {
	a := newApprovalEnv(t)
	h := strings.Repeat("c", 64)
	a.ask(t, h, "req-3", "Bash", `{"command":"ls"}`)
	header := func(k, v string) func(*http.Request) {
		return func(r *http.Request) {
			if v == "" {
				r.Header.Del(k)
				return
			}
			r.Header.Set(k, v)
		}
	}
	for name, tc := range map[string]struct {
		who    string
		epoch  int
		change []func(*http.Request)
		want   int
	}{
		"another tenant":       {"bob", 1, nil, http.StatusNotFound},
		"API token":            {"alice", 1, []func(*http.Request){header("X-Test-Token", "1")}, http.StatusForbidden},
		"cross-site":           {"alice", 1, []func(*http.Request){header("Sec-Fetch-Site", "cross-site")}, http.StatusForbidden},
		"sibling site":         {"alice", 1, []func(*http.Request){header("Sec-Fetch-Site", "same-site")}, http.StatusForbidden},
		"no origin":            {"alice", 1, []func(*http.Request){header("Sec-Fetch-Site", "")}, http.StatusForbidden},
		"foreign origin":       {"alice", 1, []func(*http.Request){header("Sec-Fetch-Site", ""), header("Origin", "https://evil.example.com")}, http.StatusForbidden},
		"plain form post":      {"alice", 1, []func(*http.Request){header("HX-Request", "")}, http.StatusForbidden},
		"card of an old lease": {"alice", 2, nil, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			code, body := a.click(t, tc.who, h, proto.Allow, tc.epoch, tc.change...)
			require.Equal(t, tc.want, code, body)
			if code == http.StatusOK {
				require.Contains(t, body, "out of date")
			}
		})
	}
	// The lease moves on after the card was drawn.
	a.set(t, bson.E{Key: "leaseEpoch", Value: 2})
	a.epoch = 2
	_, body := a.click(t, "alice", h, proto.Allow, 1)
	require.Contains(t, body, "out of date")
	// The store takes no answer for a request of the old lease.
	a.takesNoAnswer(h)
	_, body = a.click(t, "alice", h, proto.Allow, 2)
	require.Contains(t, body, "no longer waiting", "the request belongs to the old lease")
	require.Empty(t, a.audits)
}
