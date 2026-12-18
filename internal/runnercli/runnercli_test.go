package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestRunnerName(t *testing.T) {
	for in, want := range map[string]string{
		"Devs-MacBook-Pro.local": "devs-macbook-pro",
		"gpu-box.lan":               "gpu-box",
		"  ":                     "runner",
		"Ünïcode_box":            "n-code-box",
	} {
		require.Equal(t, want, RunnerName(in), in)
	}
}

func TestCheckHubURL(t *testing.T) {
	for _, ok := range []string{"https://iamhero.dev", "https://iamhero.dev/x", "http://localhost:3000"} {
		_, err := CheckHubURL(ok)
		require.NoError(t, err, ok)
	}
	for _, bad := range []string{"http://iamhero.dev", "iamhero.dev", "ftp://x", ""} {
		_, err := CheckHubURL(bad)
		require.Error(t, err, bad)
	}
}

func fakeDoctor(free float64, have map[string]string) *Doctor {
	return &Doctor{
		Run: func(_ context.Context, name string, _ ...string) (string, error) {
			if v, ok := have[name]; ok {
				return v, nil
			}
			return "", errors.New("not found")
		},
		FreeGB: func(string) (float64, error) { return free, nil },
	}
}

func TestDoctor_Levels(t *testing.T) {
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 2, MinFreeGB: 20}
	cs := fakeDoctor(100, map[string]string{"herdr": "herdr 0.9.5", "docker": "28.1"}).Checks(context.Background(), cfg)
	require.False(t, Failed(cs))
	require.Equal(t, "docker 28.1", cs[3].Detail)
	require.Equal(t, model.CheckOK, cs[3].Level, "a running Docker serves agent boxes")

	cs = fakeDoctor(5, nil).Checks(context.Background(), cfg)
	require.True(t, Failed(cs), "5 GB free is below 20")
	require.Equal(t, model.CheckWarn, cs[2].Level, "no herdr is a warning")
	require.Equal(t, model.CheckWarn, cs[3].Level, "no container runtime is a warning")

	cfg.MaxRuns = 0
	require.Equal(t, model.CheckFail, fakeDoctor(100, nil).Checks(context.Background(), cfg)[0].Level)
}

type memSecrets struct{ tok string }

func (m *memSecrets) Get() (string, error) { return m.tok, nil }
func (m *memSecrets) Set(t string) error   { m.tok = t; return nil }
func (m *memSecrets) Delete() error        { m.tok = ""; return nil }

// TestConnect_PairsAndSavesTokenAndConfig runs Connect against a fake hub
// that approves on the second poll.
func TestConnect_PairsAndSavesTokenAndConfig(t *testing.T) {
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(t.TempDir(), "runner.json"))
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case proto.PathPair:
			require.NoError(t, json.NewEncoder(w).Encode(proto.PairResponse{Code: "ABCD-EFGH", Secret: "s3", URL: "http://hub/settings/runners?code=ABCDEFGH", ExpiresIn: 600, Interval: 0})) //nolint:gosec // the pairing secret is the point of this reply
		case proto.PathPairPoll:
			var req proto.PollRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			require.Equal(t, "s3", req.Secret)
			out := proto.PollResponse{State: "pending"}
			if polls.Add(1) > 1 {
				out = proto.PollResponse{State: "approved", Token: "ihrn_" + strings.Repeat("a", 43), RunnerID: "r1", Name: "box"}
			}
			require.NoError(t, json.NewEncoder(w).Encode(out))
		}
	}))
	t.Cleanup(srv.Close)
	hub := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	sec := &memSecrets{}
	var out bytes.Buffer
	cfg, err := Connect(context.Background(), &out, hub, sec)
	require.NoError(t, err)
	require.Contains(t, out.String(), "ABCD-EFGH")
	require.Equal(t, "ihrn_"+strings.Repeat("a", 43), sec.tok)
	loaded, err := LoadConfig()
	require.NoError(t, err)
	require.Equal(t, cfg, loaded)
	require.Equal(t, "r1", loaded.RunnerID)
	require.Equal(t, DefaultMaxRuns, loaded.MaxRuns)
}

type fakeHub struct {
	calls atomic.Int32
	err   error
}

func (f *fakeHub) Hello(context.Context, *proto.Hello) (*proto.HelloResponse, error) {
	f.calls.Add(1)
	return &proto.HelloResponse{}, f.err
}

func (f *fakeHub) Lease(ctx context.Context) (*proto.Run, error) {
	<-ctx.Done()
	return nil, nil
}

func (f *fakeHub) Report(context.Context, string, *proto.Report) (*proto.ReportReply, error) {
	return &proto.ReportReply{}, nil
}

func TestServe_StopsWhenRevoked(t *testing.T) {
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 1}
	err := Serve(context.Background(), &fakeHub{err: ErrRevoked}, "v", cfg, fakeDoctor(50, nil), zap.NewNop())
	require.ErrorIs(t, err, ErrRevoked)
}

func TestServe_KeepsGoingWhenHubIsDownUntilCancelled(t *testing.T) {
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 1}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	h := &fakeHub{err: errors.New("connection refused")}
	require.NoError(t, Serve(ctx, h, "v", cfg, fakeDoctor(50, nil), zap.NewNop()))
	require.Equal(t, int32(1), h.calls.Load())
}

func (f *fakeHub) PushToken(context.Context, string, string) (string, error) {
	return "", errors.New("no app")
}

func (f *fakeHub) OpenPR(context.Context, string, *proto.OpenPRRequest) (*proto.Delivery, error) {
	return nil, errors.New("no app")
}

func (f *fakeHub) Deliver(context.Context, string, *proto.Delivery) error { return nil }

func TestHubError_UsesTheHubsMessage(t *testing.T) {
	e := &HubError{Path: "/x", Status: 403, Message: `{"error":{"code":"FORBIDDEN","message":"the iamhero GitHub App has no access to this repo"}}`}
	require.Equal(t, "the iamhero GitHub App has no access to this repo", e.Error())
	require.Contains(t, (&HubError{Path: "/x", Status: 502, Message: "<html>"}).Error(), "answered 502")
}

func (f *fakeHub) Handover(context.Context, string) error { return nil }

func (f *fakeHub) AttachFile(context.Context, string, string, []byte) error { return nil }
