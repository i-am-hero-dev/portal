package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestColdKeeperRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		stale      bool
	}{
		{"mid tool", model.KeeperLost, false},
		{"waiting on a question", model.KeeperBlocked, false},
		{"missing folder", model.KeeperMissing, false},
		{"stale lease", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			run := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7}
			spec := KeeperSpec(run, newUUID())
			spec.Options["pipeline"] = keeperPipeline
			spec.WorkDir = filepath.Join(data, "runs", run.ID)
			if tc.want != model.KeeperMissing {
				require.NoError(t, os.MkdirAll(spec.WorkDir, 0o700))
			}
			rec := agent.Recovery{Active: true, Turn: 1, InFlight: &agent.ToolCall{Name: "Write", Input: json.RawMessage(`{"file":"draft"}`)}}
			if tc.want == model.KeeperBlocked {
				rec.Blockers = []agent.Approval{{ID: "question", Tool: "AskUserQuestion"}}
			}
			reg, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
			require.NoError(t, err)
			require.NoError(t, reg.Save(host.Record{Spec: spec, NextSeq: 1, Kept: true, Recovery: &rec}))
			reports := make(chan proto.Report, 16)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if noEndedRuns(w, r) {
					return
				}
				assert.Equal(t, "7", r.Header.Get(proto.LeaseHeader))
				if r.URL.Path == fmt.Sprintf(proto.PathSessionCommandsFmt, run.ID) {
					assert.False(t, tc.stale)
					var q proto.CommandRequest
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&q))
					assert.Equal(t, proto.CommandClose, q.Op)
					assert.Equal(t, spec.ID, q.Session)
					assert.NoError(t, json.NewEncoder(w).Encode(proto.CommandReply{}))
					return
				}
				assert.Equal(t, fmt.Sprintf(proto.PathReportFmt, run.ID), r.URL.Path)
				var rep proto.Report
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&rep))
				reports <- rep
				if tc.stale {
					w.Header().Set(proto.LeaseHeader, "stale")
					w.WriteHeader(http.StatusConflict)
					return
				}
				state := model.RunRunning
				if rep.KeeperIssue == model.KeeperMissing {
					state = model.RunFailed
				}
				assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: state}))
			}))
			defer srv.Close()
			for iteration := range 3 {
				pool := &keeperPool{}
				_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "paired"), &Config{DataDir: data, KeeperSessions: true}, zap.NewNop(), pool)
				func() {
					defer shutdown()
					if tc.want == model.KeeperMissing && iteration > 0 {
						return
					}
					select {
					case beat := <-reports:
						require.Empty(t, beat.KeeperIssue)
					case <-time.After(15 * time.Second):
						t.Fatal("no lease check")
					}
					if !tc.stale {
						select {
						case rep := <-reports:
							require.Equal(t, tc.want, rep.KeeperIssue)
							require.Equal(t, spec.ID, rep.SessionID)
						case <-time.After(15 * time.Second):
							t.Fatalf("missing recovery report: %v", pool.hostOf(run.ID).LoadErrors())
						}
					}
					if tc.stale {
						// The session is not opened. The runner asks once more, in the
						// background: a run that ended has to be cleaned up (finishEnded).
						select {
						case again := <-reports:
							again.Number = 0
							require.Equal(t, proto.Report{State: model.RunPreparing, KeeperSession: true}, again)
						case <-time.After(15 * time.Second):
							t.Fatal("the run was not looked at again")
						}
					}
					if tc.stale || tc.want == model.KeeperMissing {
						require.Empty(t, pool.hostOf(run.ID).List())
						return
					}
					list := pool.hostOf(run.ID).List()
					require.Len(t, list, 1)
					require.Equal(t, agent.StateIntervention, list[0].State)
					session, getErr := pool.hostOf(run.ID).Get(spec.ID)
					require.NoError(t, getErr)
					events, readErr := session.Log().Since(0)
					var gap *agent.GapError
					if errors.As(readErr, &gap) {
						events, readErr = session.Log().Since(gap.Oldest - 1)
					}
					require.NoError(t, readErr)
					for _, e := range events {
						require.NotEqual(t, agent.EventSent, e.Kind)
						require.NotEqual(t, agent.EventRecovered, e.Kind)
					}
				}()
				require.Empty(t, reports)
				require.NoDirExists(t, filepath.Join(keeperBase(data, run.ID), "1"))
			}
			rows, problems := reg.Load()
			require.Empty(t, problems)
			if tc.want == model.KeeperMissing {
				require.Empty(t, rows)
				require.NoDirExists(t, spec.WorkDir)
				require.Empty(t, keeperChecks(&Config{DataDir: data}))
				return
			}
			require.Len(t, rows, 1)
			require.NotNil(t, rows[0].Recovery)
			require.Empty(t, rows[0].Recovery.SelfCheck)
			require.Zero(t, rows[0].Recovery.Attempts)
			require.Contains(t, keeperRecoveryMessage(*rows[0].Recovery), "Write")
			require.Contains(t, keeperRecoveryMessage(*rows[0].Recovery), "draft")
		})
	}
}

func TestKeeperFailureNeedsConfirmation(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	reg, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
	require.NoError(t, err)
	run := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7}
	spec := KeeperSpec(run, newUUID())
	require.NoError(t, reg.Save(host.Record{Spec: spec, Kept: true}))
	for _, state := range []string{model.RunRunning, model.RunFailed} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: state}))
		}))
		ctx, cancel := context.WithTimeout(proto.WithLeaseEpoch(t.Context(), 7), 500*time.Millisecond)
		reportErr := NewClient(srv.URL, "paired").keeperIssue(ctx, data, run.ID, spec.ID, model.KeeperFailed)
		cancel()
		srv.Close()
		rows, problems := reg.Load()
		require.Empty(t, problems)
		if state == model.RunFailed {
			require.NoError(t, reportErr)
			require.Empty(t, rows)
		} else {
			require.Error(t, reportErr)
			require.Len(t, rows, 1)
		}
	}
}

func TestHostedCodexLostDaemon(t *testing.T) {
	data := t.TempDir()
	run := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7}
	spec := KeeperSpec(run, newUUID())
	spec.Options["pipeline"] = model.CodexPipeline
	spec.Options["daemon"] = "instance-123"
	spec.WorkDir = data
	spec.Existing = true
	base := keeperBase(data, run.ID)
	require.NoError(t, os.MkdirAll(base, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(base, "thread"), []byte("old"), 0600))
	registry, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
	require.NoError(t, err)
	require.NoError(t, registry.Save(host.Record{Spec: spec, NextSeq: 4, Kept: true, Recovery: &agent.Recovery{Active: true}}))
	reports := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if noEndedRuns(w, q) {
			return
		}
		assert.Equal(t, "7", q.Header.Get(proto.LeaseHeader))
		var r proto.Report
		assert.NoError(t, json.NewDecoder(q.Body).Decode(&r))
		reports <- r.KeeperIssue
		state := model.RunRunning
		if r.KeeperIssue != "" {
			state = model.RunFailed
		}
		assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: state}))
	}))
	defer srv.Close()
	_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "paired"), &Config{DataDir: data, CodexSessions: true}, zap.NewNop(), &keeperPool{})
	shutdown()
	close(reports)
	var got []string
	for v := range reports {
		got = append(got, v)
	}
	require.Equal(t, []string{"", model.CodexLost}, got)
	rows, problems := registry.Load()
	require.Empty(t, problems)
	require.Empty(t, rows)
}
