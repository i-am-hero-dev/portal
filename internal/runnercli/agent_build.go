package runnercli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"iamhero.dev/internal/runner/proto"
)

// agentRun builds the agent of a run: its sandbox config, MCP servers,
// secrets and log. The review session of review@v1 is built the same way.
func (l *Loop) agentRun(ctx context.Context, r *proto.Run, ws *Workspace, f Folders, ep HostEndpoint, session string, rcs []*Recipe, skills []runSkill, secrets map[string]string, ship *LogShipper, feedback string) (*AgentRun, error) {
	if r.MCPToken == "" && r.Review == nil && r.QA == nil { // an automatic review and a QA walk talk to nothing
		return nil, errors.New("the hub sent no MCP token for this run")
	}
	workspace := f.Scratch
	if len(f.Repos) > 0 {
		workspace = filepath.Dir(f.Repos[0]) // runs/<TASK>: all repo clones of the task
	}
	extra, err := buildAgentConfig(rcs, r.ID, settingsDir(l.Cfg.DataDir, r.ID))
	if err != nil {
		return nil, err
	}
	extra.BrowserNote = browserNote(r.Repos, rcs)
	extra.SkillNote = skillNote(skills)
	extra.BranchNote = ws.behindNote(ctx, f.Repos)
	if strings.Contains(extra.BranchNote, unservedNote) {
		extra.BranchNote += unservedAuto
	}
	if extra.Forwards, err = l.agentForwards(ctx, r.ID, rcs); err != nil {
		return nil, err
	}
	extra.Hosts = append(extra.Hosts, r.AgentHosts...) // the run's template (HERO-286)
	a := &AgentRun{
		DataDir: l.Cfg.DataDir, Run: r, Workspace: workspace, Objects: ws.ObjectDirs(f), ConfigDir: l.configDir(r.ID),
		Endpoint: ep, HubURL: l.HubURL, SessionID: session, Log: l.Log, Extra: extra,
		SecretEnv: append(agentSecretEnv(secrets, rcs), templateSecretEnv(r, secrets)...), Feedback: feedback,
		ModCache: goModCache(ctx), Runtime: l.Cfg.SandboxRuntime(),
	}
	if a.Runtime == SandboxDocker {
		if a.GoCache, a.dropGoCache, err = runGoCache(ctx, ws.Cfg.DataDir, r.ID, l.Log); err != nil {
			return nil, err
		}
	}
	// Every stream line goes to the hub and to a timed copy on this disk.
	a.Local = newLocalAgentLog(ws.Cfg.DataDir, r.TaskKey, r.ID, l.Log)
	a.Out = func(text string) {
		ship.Write(text)
		a.Local.Write(text)
	}
	return a, nil
}

// launch starts a built agent (tests replace the start with StartAgent).
func (l *Loop) launch(ctx context.Context, a *AgentRun) (done <-chan error, stop func(), err error) {
	if l.StartAgent != nil {
		return l.StartAgent(ctx, a)
	}
	return a.Start(ctx)
}
