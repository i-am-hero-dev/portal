package runnercli

import (
	"context"
	"crypto/rand"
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
	if l.workApart(ctx, r) {
		return
	}
	log := l.Log.With(zap.String("run", r.ID), zap.String("task", r.TaskKey), zap.String("mode", r.Mode))
	ws := l.workspace()
	awake := l.newRunAwake(log)
	defer awake.end()
	// Reports use a context of their own: after a shutdown the runner still
	// tells the hub that it exited and cleaned up.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxRunLife)
	defer cancel()
	var folders Folders
	session := ""
	// The preparing heartbeat reports from its own goroutine while work
	// fills in the folder and the session: they go through shown.
	shown := &reported{}
	report := func(state string, exit *int) (*proto.ReportReply, error) {
		folder, sess := shown.get()
		rep, err := l.Hub.Report(rctx, r.ID, &proto.Report{State: state, Folder: folder, ExitCode: exit, SessionID: sess, Step: shown.getStep(), Steps: shown.trail.list(), LimitUntil: shown.getLimit()})
		awake.heard(err == nil)
		return rep, err
	}
	fail := func(why string) {
		code := -1
		if _, err := l.Hub.Report(rctx, r.ID, &proto.Report{State: model.RunExited, ExitCode: &code, Error: trimReason(why)}); err != nil {
			log.Warn("report exited", zap.Error(err))
		}
	}
	var ep HostEndpoint
	if r.Mode == model.ModeAuto {
		// A pipeline this binary does not have is refused before anything
		// is prepared: the hub should not have leased it (it filters by the
		// pipelines in hello), so this is defence in depth.
		if _, err := lookupPipeline(runPipeline(r)); err != nil {
			fail(err.Error())
			return
		}
		var err error
		if ep, err = l.endpoint(r); err != nil {
			fail(err.Error())
			return // refused before anything was prepared
		}
	}
	if _, err := report(model.RunPreparing, nil); err != nil {
		// Nothing was prepared and the hub does not know we took it: no
		// cleanup report, which would close the run as if it ran; the hub requeues an unconfirmed lease.
		log.Warn("report preparing", zap.Error(err))
		return
	}
	defer func() {
		at := folders.Main()
		if r.InFolder() {
			at, _ = shown.get() // the saved folder stays; the run's own is gone
		}
		l.cleanup(rctx, r.ID, ws, folders, at, log)
	}()
	if err := markOwnRun(l.Cfg.DataDir, r.ID); err != nil {
		log.Warn("write the run down: a crash would leave its containers", zap.Error(err))
	}
	if r.Mode == model.ModeAuto {
		// The run's Claude config (session, settings) goes with the run,
		// also when the agent never started.
		defer func() {
			for _, d := range []string{l.configDir(r.ID), settingsDir(l.Cfg.DataDir, r.ID)} {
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
	reportFailed := fail
	fail = func(why string) {
		stopPrep() // no "preparing" after "exited", however long the teardown takes
		reportFailed(why)
	}
	var err error
	if r.Mode == model.ModeAuto || r.TakeOver {
		// A take-over reuses the auto run's clone.
		if err = l.keepers.evict(ctx, r.TaskKey, r.ID); err == nil {
			folders, err = ws.PrepareClones(ctx, r.ID, r.TaskKey, r.Repos, r.Merged...)
		}
	} else {
		folders, err = ws.Prepare(ctx, r.ID, r.TaskKey, r.Repos, r.Merged...)
	}
	if err == nil && startsRound(r) {
		err = ws.bringUpToDate(ctx, r.ID, folders, r.Merged)
	}
	if err == nil && r.Mode == model.ModeAuto && isCheck(runPipeline(r)) {
		err = ws.checkoutDefaultAll(ctx, folders)
	}
	shown.setFolder(folders.Main())
	if err != nil {
		log.Error("prepare run folders", zap.Error(err))
		fail("could not prepare: " + err.Error())
		return
	}
	rcs, secrets, teardown, unserved, why := l.recipesOrMerge(ctx, rctx, r, ws, folders, report, log)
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
	// The run's output goes to the hub for the task page's log tail,
	// masked here, whatever the hub does with it.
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
			ship: ship, report: report, stopPrep: stopPrep, fail: fail, log: log, step: shown.setStep, trail: &shown.trail, skills: skills, unserved: unserved, atLimit: l.newLimitWait(shown, report, log),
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
	// on its line and stays out of review.
	noResult := ""
	// A check run reviews work already on the default branch: it leaves no
	// commits by design, delivers nothing and leaves the task's status alone.
	check := r.Mode == model.ModeAuto && isCheck(runPipeline(r))
	if r.Mode == model.ModeAuto && exit == 0 && verifyWhy == "" && !check {
		noResult = ws.noResultWhy(rctx, folders)
		verifyWhy = noResult
	}
	shown.trail.closeOpen("stopped")
	l.reportExit(rctx, r.ID, report, exit, verifyWhy, shown.getStep(), shown.trail.list(), log)
	log.Info("run exited", zap.Int("exit", exit))
	if r.Mode == model.ModeAuto && len(folders.Repos) > 0 {
		if kerr := l.Cfg.keepSession(l.configDir(r.ID), filepath.Dir(folders.Main()), session); kerr != nil {
			log.Warn("keep the agent's session for take-over", zap.Error(kerr))
		}
	}
	for _, ferr := range ws.FetchOut(rctx, folders) {
		log.Warn("fetch the agent's branch", zap.Error(ferr))
	}
	// An auto run delivers (push, PR) only when it ended green: a red or
	// stopped verify must not become a pull request. The
	// branch stays in the run folder for a take-over.
	stuck := 0
	if !check && (r.Mode != model.ModeAuto || exit == 0) {
		var derrs []error
		stuck, derrs = ws.deliver(rctx, l.Hub, r.ID, r.Title, folders, l.deliveryWay(r))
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
	// task out of review: review would show work nobody can see.
	if r.Mode == model.ModeAuto && exit == 0 && stuck == 0 && noResult == "" && !check {
		if err := l.Hub.Handover(rctx, r.ID, false); err != nil {
			log.Warn("hand over to review", zap.Error(err))
		}
	}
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
		case runEnded(err):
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
