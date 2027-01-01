package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/providers/claude/runner"
	"github.com/i-am-hero-dev/agents/transport"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/testfiles"
)

func TestRefuseDanger(t *testing.T) {
	tests := []struct {
		name    string
		run     proto.Run
		refused string
	}{
		{name: "bare host", run: proto.Run{Mode: model.ModeHandsOn, Danger: true}, refused: "only in a sandbox"},
		{name: "codex", run: proto.Run{Mode: model.ModeAuto, Pipeline: model.CodexPipeline, Danger: true}, refused: "not supported for Codex"},
		{name: "sandboxed session", run: proto.Run{Mode: model.ModeAuto, Pipeline: keeperPipeline, Danger: true}},
		{name: "bare host with approvals", run: proto.Run{Mode: model.ModeHandsOn}},
	}
	for i := range tests {
		tt := &tests[i]
		t.Run(tt.name, func(t *testing.T) {
			var got proto.Report
			var states []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var rep proto.Report
				_ = json.NewDecoder(req.Body).Decode(&rep)
				if states = append(states, rep.State); rep.Error != "" {
					got = rep
				}
				_ = json.NewEncoder(w).Encode(proto.ReportReply{})
			}))
			defer srv.Close()
			tt.run.ID, tt.run.LeaseEpoch = "0123456789abcdef01234567", 1
			l := &Loop{Cfg: &Config{}, Log: zap.NewNop(), Hub: NewClient(srv.URL, "paired")}
			require.Equal(t, tt.refused != "", l.refuseDanger(context.Background(), &tt.run))
			require.Contains(t, got.Error, tt.refused)
			if tt.refused != "" {
				require.Equal(t, []string{model.RunExited, model.RunCleaned}, states)
			}
		})
	}
}

// A hosted session can ask a person, so only danger mode lets it skip that.
func TestSetPermissions_HostedAsksUnlessDanger(t *testing.T) {
	var guarded, danger client.SessionConfig
	setPermissions(&guarded, &proto.Run{Mode: model.ModeAuto, Pipeline: keeperPipeline})
	require.Equal(t, "default", guarded.PermissionMode)
	require.Empty(t, guarded.ExtraArgs)
	setPermissions(&danger, &proto.Run{Mode: model.ModeAuto, Pipeline: keeperPipeline, Danger: true})
	require.Equal(t, "bypassPermissions", danger.PermissionMode)
	require.Equal(t, []string{"--disallowedTools", model.QuestionTool}, danger.ExtraArgs)
}

// An orchestrator has no tool but iamhero's, and those need no approval: it can
// neither ask a person nor wait for one.
func TestSetPermissions_OrchestratorWaitsForNobody(t *testing.T) {
	var cfg client.SessionConfig
	setPermissions(&cfg, &proto.Run{Mode: model.ModeAuto, Pipeline: keeperPipeline, Orchestrator: true})
	require.Equal(t, "default", cfg.PermissionMode)
	require.Equal(t, []string{"--tools", "", "--allowedTools", "mcp__iamhero"}, cfg.ExtraArgs)
}

// Nobody is beside a session that reviews, and it may change nothing.
func TestSetPermissions_AReviewerWaitsForNobody(t *testing.T) {
	var cfg client.SessionConfig
	setPermissions(&cfg, &proto.Run{Mode: model.ModeAuto, Pipeline: keeperPipeline, ReviewModel: "claude-sonnet-5-6", Danger: true})
	require.Equal(t, "default", cfg.PermissionMode)
	require.Equal(t, []string{"--tools", "Bash,Read,Grep,Glob", "--allowedTools", "Bash,Read,Grep,Glob,mcp__iamhero"}, cfg.ExtraArgs)
}

// The real command line of a standard run: a headless agent has nobody to ask
// and works with everything allowed. Any other run would keep the checks.
func TestStandardPipelineArgs(t *testing.T) {
	t.Parallel()
	const skip = "--dangerously-skip-permissions"
	for name, tc := range map[string]struct {
		run  proto.Run
		skip bool
	}{
		"auto@v1":            {proto.Run{Mode: model.ModeAuto, Pipeline: model.DefaultPipeline}, true},
		"an older hub's run": {proto.Run{Mode: model.ModeAuto}, true},
		"review@v1":          {proto.Run{Mode: model.ModeAuto, Pipeline: "review@v1"}, true},
		"hosted session":     {proto.Run{Mode: model.ModeAuto, Pipeline: keeperPipeline}, false},
		"bare machine":       {proto.Run{Mode: model.ModeHandsOn}, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			argv, fake := filepath.Join(dir, "argv"), filepath.Join(dir, "claude")
			testfiles.WriteProgram(t, fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > '"+argv+"'\ncat > /dev/null\n"))
			a := &AgentRun{Run: &tc.run, SessionID: newUUID()}
			got := runFakeCLI(t, a, fake, argv, dir)
			args := strings.Split(string(got), "\n")
			require.Equal(t, tc.skip, slices.Contains(args, skip), string(got))
			require.NotContains(t, args, "bypassPermissions")
		})
	}
}

// Every standard run gets a box on both runtimes, and none without one.
func TestAgentSandbox_NeverTheBareMachine(t *testing.T) {
	a := AgentRun{Run: &proto.Run{ID: "0123456789abcdef01234567", Mode: model.ModeAuto}, HubURL: "https://hub.example.com", Endpoint: HostEndpoint{Base: "https://model.example.com"}, ConfigDir: t.TempDir(), Workspace: t.TempDir()}
	for _, rt := range []string{SandboxDocker, SandboxApple} {
		a.Runtime = rt
		box, _, err := a.sandbox()
		require.NoError(t, err, rt)
		require.NotNil(t, box)
	}
	a.Runtime = "host"
	_, _, err := a.sandbox()
	require.ErrorContains(t, err, "never runs on the bare machine")
}

// runFakeCLI returns the arguments that the fake CLI wrote. A start is tried again only when the
// new file still counts as open for writing (text file busy); another failure is shown with
// the error of Run.
func runFakeCLI(t *testing.T, a *AgentRun, fake, argv, dir string) []byte {
	t.Helper()
	var runErr error
	for range 5 {
		_, runErr = a.claude(transport.Local{Binary: fake}).Run(t.Context(), runner.Input{Prompt: "go", WorkDir: dir, ExtraArgs: a.claudeArgs("{}")})
		got, err := os.ReadFile(argv) //nolint:gosec // the test's own file
		if err == nil {
			return got
		}
		if !errors.Is(runErr, syscall.ETXTBSY) {
			break
		}
	}
	require.FailNow(t, "the fake CLI wrote no arguments", "run: %v", runErr)
	return nil
}
