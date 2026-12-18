package prodcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func testChecker(srv *httptest.Server) *Checker {
	return &Checker{Client: srv.Client(), Now: utc.Now, Validate: func(string) error { return nil }}
}

func TestRun_StatusAndBody(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	c := testChecker(srv)
	ctx := context.Background()

	ok := c.Run(ctx, "S1", model.ProdSpec{URL: srv.URL, Status: 200, Body: `"ok"`})
	require.True(t, ok.Pass, ok.Reason)
	require.Equal(t, 200, ok.Status)
	require.Equal(t, `{"status":"ok"}`, ok.Excerpt)
	require.Equal(t, 15, ok.Bytes)
	require.Equal(t, "application/json", ok.ContentType)
	require.GreaterOrEqual(t, ok.DurationMs, int64(0))

	bad := c.Run(ctx, "S2", model.ProdSpec{URL: srv.URL, Status: 503, Body: "down"})
	require.False(t, bad.Pass)
	require.Equal(t, `status 200, expected 503; the body does not contain "down"`, bad.Reason)
}

func TestRun_RefusedURLAndDeadServerFail(t *testing.T) {
	real := New()
	r := real.Run(context.Background(), "S1", model.ProdSpec{URL: "https://127.0.0.1/healthz", Status: 200})
	require.False(t, r.Pass)
	require.Contains(t, r.Reason, "private or local address")

	srv := httptest.NewTLSServer(http.NotFoundHandler())
	c := testChecker(srv)
	srv.Close()
	r = c.Run(context.Background(), "S1", model.ProdSpec{URL: srv.URL, Status: 200})
	require.False(t, r.Pass)
	require.Contains(t, r.Reason, "request failed")
}

func TestParseProdSpec(t *testing.T) {
	spec, ok := model.ParseProdSpec("@prod\nScenario: health\nThen GET https://iamhero.dev/healthz\nAnd expect status 200\nAnd expect body contains \"ok\"")
	require.True(t, ok)
	require.Equal(t, model.ProdSpec{URL: "https://iamhero.dev/healthz", Status: 200, Body: "ok"}, spec)
	_, ok = model.ParseProdSpec("Scenario: x\nThen it works")
	require.False(t, ok)
}

func TestWithMachineChecks_ReplacesTheAgentsAnswer(t *testing.T) {
	answers := []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "reasoning"}, {ID: "S2", Result: "pass", EvidenceKind: "test"}}
	got := model.WithMachineChecks(answers, []model.ProdCheck{{ScenarioID: "S1", Pass: false}})
	require.Len(t, got, 2)
	require.Equal(t, "S2", got[0].ID)
	require.Equal(t, model.ScenarioResult{ID: "S1", Result: "fail", EvidenceKind: "prod_check", Confidence: 100, Evidence: "iamhero ran the check"}, got[1])
}
