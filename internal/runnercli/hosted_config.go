package runnercli

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// hostedFolder is where the session works: the folder it was asked to start
// in, which is only opened and never cleaned up, a copy of the run's repo, or
// a scratch folder of its own when the project has no repo.
func (l *Loop) hostedFolder(ctx context.Context, r *proto.Run) (string, error) {
	if r.InFolder() {
		return boxFolder(r.Start.Folder, l.Cfg)
	}
	if r.ReviewModel != "" {
		return l.reviewFolder(ctx, r)
	}
	if len(r.Repos) > 0 {
		return l.hostedCopy(ctx, r)
	}
	folders, err := l.workspace().Prepare(ctx, r.ID, r.TaskKey, nil)
	if err != nil {
		return "", err
	}
	return folders.Scratch, nil
}

func (l *Loop) hostedReady(r *proto.Run) error {
	p := l.keepers
	if p == nil || p.host == nil || !l.Cfg.KeeperSessions || l.Cfg.SandboxRuntime() != SandboxDocker || r.LeaseEpoch <= 0 {
		return errors.New("hosted Docker session unavailable")
	}
	if r.MCPToken == "" {
		return errors.New("missing task token")
	}
	return nil
}

// firstConfig is hostedConfig for a run that has not started. The setup of its
// test services can take minutes: the hub hears meanwhile that the run is being
// prepared, and a run it ended is not prepared any further.
func (l *Loop) firstConfig(ctx context.Context, r *proto.Run, work string) (host.Spec, client.SessionConfig, error) {
	if worksInCopy(r, work) {
		prep, stop := l.beatPreparing(ctx, l.hostedReport(ctx, r.ID), l.Log)
		defer stop()
		ctx = prep
	}
	id := newUUID()
	spec, cfg, err := l.hostedConfig(ctx, r, id, work)
	if err == nil {
		err = l.openBox(ctx, &cfg)
	}
	if err != nil {
		l.dropBox(ctx, r.ID, id)
	}
	return spec, cfg, err
}

// dropBox removes the box of a session that did not start. An agent that runs
// in it all the same keeps it.
func (l *Loop) dropBox(ctx context.Context, run, id string) {
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if err := (transport.Engine{}).RemoveIdleKeptSandbox(end, id); err != nil {
		l.Log.Warn("remove the box of a session that did not start", zap.String("run", run), zap.Error(err))
	}
}

// hostedReport reports the state of a hosted session's run.
func (l *Loop) hostedReport(ctx context.Context, run string) func(string, *int) (*proto.ReportReply, error) {
	return func(state string, exit *int) (*proto.ReportReply, error) {
		return l.Hub.Report(ctx, run, &proto.Report{State: state, ExitCode: exit, KeeperSession: true})
	}
}

// hostedConfig builds the sandbox and the agent's arguments, the same for the
// first start and for a retry.
func (l *Loop) hostedConfig(ctx context.Context, r *proto.Run, id, work string) (host.Spec, client.SessionConfig, error) {
	var spec host.Spec
	var cfg client.SessionConfig
	if err := l.hostedReady(r); err != nil {
		return spec, cfg, err
	}
	ep, err := l.endpoint(r)
	if err != nil {
		return spec, cfg, err
	}
	a := AgentRun{Run: r, Workspace: work, ConfigDir: l.configDir(r.ID), Endpoint: ep, HubURL: l.HubURL, Runtime: SandboxDocker, SessionID: id, image: l.Cfg.agentImage}
	if worksInCopy(r, work) {
		if err = l.equipCopy(ctx, r, &a); err != nil {
			return spec, cfg, err
		}
	}
	if r.Orchestrator { // it works in no repo, so no recipe gave it settings
		if a.Extra.Settings, err = lostCallSettings(settingsDir(l.Cfg.DataDir, r.ID)); err != nil {
			return spec, cfg, err
		}
	}
	if err = os.MkdirAll(a.ConfigDir, 0o700); err != nil {
		return spec, cfg, err
	}
	box, mcp, err := a.sandbox()
	if err != nil {
		return spec, cfg, err
	}
	if err = l.prepareKeeperGateway(ctx, r); err != nil {
		return spec, cfg, err
	}
	spec, cfg, err = l.Cfg.PrepareKeeper(l.keepers.binary, r, id, a.Workspace, box)
	if err != nil {
		return spec, cfg, err
	}
	if err = os.WriteFile(endpointNote(l.Cfg.DataDir, r.ID), []byte(hostPort(ep.Base)), 0o600); err != nil {
		return spec, cfg, err
	}
	cfg.MCPConfigPath = mcp
	cfg.SystemPrompt = r.Rules
	cfg.Model = r.ReviewModel
	setPermissions(&cfg, r)
	cfg.ExtraArgs = append(cfg.ExtraArgs, "--strict-mcp-config", "--setting-sources", "", "--max-budget-usd", a.budget())
	if a.Extra.Settings != "" {
		cfg.ExtraArgs = append(cfg.ExtraArgs, "--settings", a.Extra.Settings)
	}
	notes := servicesNote(a.Extra.Forwards)
	if worksInCopy(r, work) {
		notes += l.workspace().behindNote(ctx, copiesIn(r, work))
	}
	cfg.ExtraArgs = append(cfg.ExtraArgs, taskArgs(r, work, notes)...)
	cfg.Env = append(cfg.Env, a.SecretEnv...)
	return spec, cfg, nil
}
