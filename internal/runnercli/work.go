package runnercli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// work runs one run: folders, the work (test command or agent), heartbeats,
// exit, delivery, hand-over (auto), cleanup.
func (l *Loop) work(ctx context.Context, r *proto.Run) {
	log := l.Log.With(zap.String("run", r.ID), zap.String("task", r.TaskKey), zap.String("mode", r.Mode))
	ws := l.workspace()
	// Reports use a context of their own: after a shutdown the runner still
	// tells the hub that it exited and cleaned up.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 24*time.Hour)
	defer cancel()
	var folders Folders
	session := ""
	// The preparing heartbeat reports from its own goroutine while work
	// fills in the folder and the session: they go through shown.
	shown := &reported{}
	report := func(state string, exit *int) (*proto.ReportReply, error) {
		folder, sess := shown.get()
		return l.Hub.Report(rctx, r.ID, &proto.Report{State: state, Folder: folder, ExitCode: exit, SessionID: sess, Step: shown.getStep()})
	}
	fail := func(why string) {
		code := -1
		if _, err := l.Hub.Report(rctx, r.ID, &proto.Report{State: model.RunExited, ExitCode: &code, Error: trimReason(why)}); err != nil {
			log.Warn("report exited", zap.Error(err))
		}
	}
	var ep HostEndpoint
	if r.Mode == model.ModeAuto {
		var err error
		if ep, err = l.endpoint(r); err != nil {
			fail(err.Error())
			return // refused before anything was prepared
		}
	}
	if _, err := report(model.RunPreparing, nil); err != nil {
		// Nothing was prepared and the hub does not know we took it: no
		// cleanup report, which would close the run as if it ran (HERO-180
		// review); the hub requeues an unconfirmed lease.
		log.Warn("report preparing", zap.Error(err))
		return
	}
	defer func() { l.cleanup(rctx, r.ID, ws, folders, log) }()
	if r.Mode == model.ModeAuto {
		// The run's Claude config (session, settings) goes with the run,
		// also when the agent never started.
		defer func() {
			for _, d := range []string{l.configDir(r.ID), l.configDir(r.ID) + ".settings"} {
				if err := os.RemoveAll(d); err != nil {
					log.Warn("remove the run's claude config", zap.Error(err))
				}
			}
		}()
	}
	// Preparing can take minutes (clone, mirror fetch, recipe, VM start):
	// heartbeat meanwhile, and stop when the hub ended the run.
	ctx, stopPrep := l.beatPreparing(ctx, report, log)
	defer stopPrep()
	var err error
	if r.Mode == model.ModeAuto || r.TakeOver {
		// A take-over reuses the auto run's clone (HERO-206).
		folders, err = ws.PrepareClones(ctx, r.ID, r.TaskKey, r.Repos)
	} else {
		folders, err = ws.Prepare(ctx, r.ID, r.TaskKey, r.Repos)
	}
	shown.setFolder(folders.Main())
	if err != nil {
		log.Error("prepare run folders", zap.Error(err))
		fail("could not prepare: " + err.Error())
		return
	}
	rcs, secrets, teardown, why := l.prepareRecipes(ctx, rctx, r, ws, folders, report, log)
	if teardown != nil {
		defer teardown() // runs before the folder cleanup (deferred earlier)
	}
	if why != "" {
		fail(why)
		return
	}
	if secrets, err = withTemplateSecrets(r, secrets); err != nil {
		log.Warn("template secrets", zap.Error(err)) // names only
		fail(trimReason(err.Error()))
		return
	}
	// The run's output goes to the hub for the task page's log tail
	// (HERO-167): masked here, whatever the hub does with it.
	ship, stopShip := l.startLog(ctx, r, ep, secrets, log)
	defer stopShip()
	var exit int
	verifyWhy := ""
	if r.Mode == model.ModeAuto {
		if err = prepareOutDir(ctx, folders); err != nil {
			log.Error("result folder", zap.Error(err))
			fail(trimReason(err.Error()))
			return
		}
		skills, serr := l.prepareSkills(ctx, r.ID, r.Skills, ws, folders)
		if serr != nil {
			log.Warn("skills", zap.Error(serr))
			fail(trimReason(serr.Error()))
			return
		}
		session = newUUID()
		shown.setSession(session)
		a := &autoRun{
			l: l, r: r, ws: ws, f: folders, ep: ep, session: session, rcs: rcs, secrets: secrets,
			ship: ship, report: report, stopPrep: stopPrep, fail: fail, log: log, step: shown.setStep, skills: skills,
		}
		var ok bool
		if exit, verifyWhy, ok = a.run(ctx); !ok {
			return
		}
	} else if exit, err = l.startOther(ctx, r, ws, folders, ship, shown, stopPrep, report, fail, log); err != nil {
		return
	}
	stopShip() // the last lines reach the hub before the run is reported exited
	// A green run that left nothing (no commits, no result files) says so
	// on its line and stays out of review (HERO-311, HERO-304).
	noResult := ""
	if r.Mode == model.ModeAuto && exit == 0 && verifyWhy == "" {
		noResult = noResultWhy(rctx, folders)
		verifyWhy = noResult
	}
	l.reportExit(rctx, r.ID, report, exit, verifyWhy, shown.getStep(), log)
	log.Info("run exited", zap.Int("exit", exit))
	if r.Mode == model.ModeAuto && len(folders.Repos) > 0 {
		if kerr := keepSession(l.configDir(r.ID), filepath.Dir(folders.Main()), session); kerr != nil {
			log.Warn("keep the agent's session for take-over", zap.Error(kerr))
		}
	}
	for _, ferr := range ws.FetchOut(rctx, folders) {
		log.Warn("fetch the agent's branch", zap.Error(ferr))
	}
	// An auto run delivers (push, PR) only when it ended green: a red or
	// stopped verify must not become a pull request (HERO-285 review). The
	// branch stays in the run folder for a take-over.
	stuck := 0
	if r.Mode != model.ModeAuto || exit == 0 {
		var derrs []error
		stuck, derrs = ws.deliver(rctx, l.Hub, r.ID, r.Title, folders)
		for _, derr := range derrs {
			log.Warn("deliver branch", zap.Error(derr))
		}
	}
	if r.Mode == model.ModeAuto && exit == 0 {
		for _, uerr := range uploadResults(rctx, l.Hub, r.ID, outDir(folders)) {
			log.Warn("result file", zap.Error(uerr))
		}
	}
	// A branch that did not reach a PR (rejected push, needs PR) keeps the
	// task out of review: review would show work nobody can see (HERO-282).
	if r.Mode == model.ModeAuto && exit == 0 && stuck == 0 && noResult == "" {
		if err := l.Hub.Handover(rctx, r.ID); err != nil {
			log.Warn("hand over to review", zap.Error(err))
		}
	}
}

func (l *Loop) startAgent(ctx context.Context, r *proto.Run, ws *Workspace, f Folders, ep HostEndpoint, session string, rcs []*Recipe, skills []runSkill, secrets map[string]string, ship *LogShipper, feedback string) (done <-chan error, stop func(), err error) {
	if r.MCPToken == "" {
		return nil, nil, errors.New("the hub sent no MCP token for this run")
	}
	workspace := f.Scratch
	if len(f.Repos) > 0 {
		workspace = filepath.Dir(f.Repos[0]) // runs/<TASK>: all repo clones of the task
	}
	extra, err := buildAgentConfig(rcs, r.ID, l.configDir(r.ID)+".settings")
	if err != nil {
		return nil, nil, err
	}
	extra.BrowserNote = browserNote(r.Repos, rcs)
	extra.SkillNote = skillNote(skills)
	if extra.Forwards, err = l.agentForwards(ctx, r.ID, rcs); err != nil {
		return nil, nil, err
	}
	extra.Hosts = append(extra.Hosts, r.AgentHosts...) // the run's template (HERO-286)
	a := &AgentRun{
		Run: r, Workspace: workspace, Objects: ws.ObjectDirs(f), ConfigDir: l.configDir(r.ID),
		Endpoint: ep, HubURL: l.HubURL, SessionID: session, Log: l.Log, Extra: extra,
		SecretEnv: append(agentSecretEnv(secrets, rcs), templateSecretEnv(r, secrets)...), Feedback: feedback,
	}
	if ship != nil {
		a.Out = ship.Write
	}
	if l.StartAgent != nil {
		return l.StartAgent(ctx, a)
	}
	return a.Start(ctx)
}

// watch heartbeats until the work ends; it stops the work when the owner
// stops the run, the hub ends it, or the runner shuts down.
func (l *Loop) watch(ctx context.Context, done <-chan error, stop func(), beat func() string, kick <-chan struct{}, report func(string, *int) (*proto.ReportReply, error), log *zap.Logger) int {
	tick := time.NewTicker(l.Beat)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return exitCode(err)
		case <-ctx.Done():
			log.Info("runner stopping: ending the run")
			stop()
			return exitCode(<-done)
		case <-tick.C: // the regular heartbeat
		case <-kick: // the state flipped: tell the hub now
		}
		rep, err := report(beat(), nil)
		switch {
		case errors.Is(err, ErrRunGone):
			log.Info("the hub ended the run: stopping it")
			stop()
			return exitCode(<-done)
		case err != nil:
			log.Warn("heartbeat failed", zap.Error(err))
		case rep.Cancel:
			log.Info("the owner stopped the run")
			stop()
			return exitCode(<-done)
		}
	}
}

// newUUID is a random (v4) UUID: the agent's session id, known before it
// starts so a later --resume can find the session.
func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
