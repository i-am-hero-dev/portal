package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/browserwalk"
	qamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/gitsha"
)

// qaWalk is one run of epic-qa@v1: an agent that sees only the brief and a signed-in browser
// walks a throwaway app against the epic's contract. The hub hears a result or the reason why
// there is none, never a pass of an app that nobody walked.
type qaWalk struct {
	l      *Loop
	r      *proto.Run
	ep     HostEndpoint
	hub    qaPoster
	app    *qaApp
	shown  *reported
	report func(string, *int) (*proto.ReportReply, error)
	log    *zap.Logger
}

func checkQAJob(r *proto.Run) error {
	j := r.QA
	if !validRepoName(j.Repo) || !gitsha.Full(j.SHA) || !runIDRe.MatchString(r.ID) || len(j.Roles) == 0 {
		return errors.New("bad QA run: it needs a repo, a full commit hash and roles")
	}
	if !reviewModel.MatchString(j.Model) {
		return fmt.Errorf("this runner has no walker %q", clip(j.Model, 60))
	}
	return nil
}

// workQA runs an epic-qa@v1 run from its folder to its result.
func (l *Loop) workQA(ctx context.Context, r *proto.Run) {
	log := l.Log.With(zap.String("run", r.ID), zap.String("epic", r.TaskKey), zap.String("commit", r.QA.SHA))
	awake := l.newRunAwake(log)
	defer awake.end()
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxRunLife)
	defer cancel()
	shown := &reported{}
	report := func(state string, exit *int) (*proto.ReportReply, error) {
		_, sess := shown.get()
		rep, err := l.Hub.Report(rctx, r.ID, &proto.Report{State: state, ExitCode: exit, SessionID: sess, Step: shown.getStep(), Steps: shown.trail.list(), LimitUntil: shown.getLimit()})
		awake.heard(err == nil)
		return rep, err
	}
	if runIDRe.MatchString(r.ID) { // it names the folders
		defer l.cleanReview(rctx, r.ID, log)
	}
	if _, err := report(model.RunPreparing, nil); err != nil {
		log.Warn("report preparing", zap.Error(err)) // the hub gives the run to another lease
		return
	}
	w := &qaWalk{l: l, r: r, shown: shown, report: report, log: log}
	err := w.start(ctx)
	exit, why := 0, ""
	if err != nil {
		log.Warn("the walk gave no result", zap.Error(err))
		exit, why = -1, err.Error()
	}
	shown.trail.closeOpen("stopped")
	l.reportExit(rctx, r.ID, report, exit, why, shown.getStep(), shown.trail.list(), log)
}

// start checks the job, walks, and tells the hub the reason when there was no walk.
func (w *qaWalk) start(ctx context.Context) error {
	var ok bool
	if w.hub, ok = w.l.Hub.(qaPoster); !ok {
		return errors.New("the hub takes no QA results")
	}
	pctx, stop := w.l.beatPreparing(ctx, w.report, w.log)
	defer stop()
	err := checkQAJob(w.r)
	if err == nil {
		w.ep, err = w.l.endpoint(w.r)
	}
	if err == nil {
		err = w.run(pctx, stop)
	}
	// A round that is over takes nothing more. A run that was ended has nobody to tell.
	if err == nil || pctx.Err() != nil || errors.Is(err, errRoundOver) || errors.Is(err, context.Canceled) {
		return err
	}
	stop() // the state is known now, and the hub may take a while to answer
	ctx, stopBeat := w.l.beatState(ctx, model.RunRunning, w.report, w.log)
	defer stopBeat()
	if serr := w.send(ctx, &qamodel.Result{NotRun: err.Error()}); serr != nil {
		w.log.Warn("tell the hub that there was no walk", zap.Error(serr))
	}
	return err
}

func (w *qaWalk) run(ctx context.Context, prepared func()) (err error) {
	if err := markOwnRun(w.l.Cfg.DataDir, w.r.ID); err != nil {
		w.log.Warn("write the run down: a crash would leave its containers", zap.Error(err))
	}
	w.shown.setStep("QA walk of " + w.r.QA.SHA[:8])
	w.shown.trail.begin("build")
	ship, stopShip := w.l.startLog(ctx, w.r, w.ep, nil, w.log)
	defer stopShip()
	if err := w.prepare(ctx, ship); err != nil {
		return fmt.Errorf("could not prepare: %w", err)
	}
	defer w.app.down()
	prepared()
	if rep, err := w.report(model.RunRunning, nil); runEnded(err) || (rep != nil && rep.Cancel) {
		return errRoundOver
	}
	ctx, stopBeat := w.l.beatState(ctx, model.RunRunning, w.report, w.log)
	defer stopBeat()
	defer func() {
		if err != nil && ctx.Err() != nil { // whatever broke, it broke because the run ended
			err = fmt.Errorf("%w: the run was ended: %w", errRoundOver, err)
		}
	}()
	said, gone, err := w.app.up(ctx)
	if err == nil {
		err = checkIdentities(w.r.QA.SHA, w.r.QA.Roles, said)
	}
	if err != nil {
		return err
	}
	w.shown.trail.end(true, "the app runs at the commit, each role is signed in")
	w.shown.trail.begin("walk")
	session := newUUID()
	w.shown.setSession(session)
	err = w.deliver(ctx, func(fix string) error { return w.walk(ctx, gone, session, fix, ship) })
	if err == nil {
		w.shown.trail.end(true, "the hub has the result")
	}
	return err
}

// prepare makes the folders and the clone at the commit, which has to be part of the
// default branch: nobody has read another one.
func (w *qaWalk) prepare(ctx context.Context, ship *LogShipper) error {
	root := filepath.Join(w.l.Cfg.DataDir, reviewsDir, w.r.ID)
	if err := os.RemoveAll(root); err != nil {
		return fmt.Errorf("clear the folder: %w", err)
	}
	_, name, _ := strings.Cut(w.r.QA.Repo, "/")
	w.app = &qaApp{run: w.r, repo: filepath.Join(root, "app", name), desk: filepath.Join(root, "desk"), out: filepath.Join(root, "out")}
	// Not the cache of the verify step: the code of every agent's branch can write to that.
	cache := filepath.Join(root, "cache")
	for _, d := range []string{filepath.Dir(w.app.repo), w.app.desk, w.app.out, cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("make the folder: %w", err)
		}
	}
	if err := browserwalk.MakeDesk(w.app.desk); err != nil {
		return err
	}
	sha := w.r.QA.SHA
	if err := w.l.workspace().cloneAt(ctx, w.r.ID, w.r.QA.Repo, sha, w.app.repo); err != nil {
		return err
	}
	if _, err := Git(ctx, w.app.repo, "merge-base", "--is-ancestor", sha, defaultRef); err != nil {
		return fmt.Errorf("the commit %s is not on the default branch: %w", sha[:8], err)
	}
	local := newLocalAgentLog(w.l.Cfg.DataDir, w.r.TaskKey, w.r.ID, w.log)
	w.app.v = &verifier{
		CacheDir: cache, ModCache: goModCache(ctx), RunID: w.r.ID + "-qa",
		Runtime: SandboxDocker, Avoid: w.l.hostsToAvoid(w.r),
		Out: func(text string) { ship.Write(text); local.Write(text) },
	}
	if w.l.qaTools != nil {
		w.l.qaTools(w.app.v)
	}
	return nil
}

// walk is one session of the walker, or its going on with a fix. When the browser ends
// there is nothing left to walk.
func (w *qaWalk) walk(ctx context.Context, gone <-chan struct{}, session, fix string, ship *LogShipper) error {
	limit := w.l.newLimitWait(w.shown, w.report, w.log)
	_, err := limit.run(ctx, func(goOn string) (int, error) {
		ag, err := w.agent(ctx, session, ship)
		if err != nil {
			return -1, err
		}
		if ag.GoOn = goOn; goOn == "" && fix != "" {
			ag.GoOn = resultFixPrompt(fix, w.app.desk)
		}
		done, stop, err := w.l.launch(ctx, ag)
		if err != nil {
			return -1, fmt.Errorf("start the walker: %w", err)
		}
		done, away := noteAway(done)
		select {
		case err = <-done:
		case <-ctx.Done():
			stop()
			<-done
			return -1, ctx.Err()
		case <-gone:
			stop()
			<-done
			return -1, errors.New("the browser ended during the walk")
		}
		if a := away(); a != nil || err == nil {
			return exitCode(err), a
		}
		return exitCode(err), fmt.Errorf("the walker stopped before it was done: %w", err)
	})
	return err
}

// agent is the walker in its box: the desk, the brief and the model. No repository, no
// cache of one, no token and no host that the hub or a recipe would add.
func (w *qaWalk) agent(ctx context.Context, session string, ship *LogShipper) (*AgentRun, error) {
	r := *w.r
	r.MCPToken, r.AgentHosts, r.Repos = "", nil, nil
	ag, err := w.l.agentRun(ctx, &r, w.l.workspace(), Folders{Scratch: w.app.desk}, w.ep, session, nil, nil, nil, ship, "")
	if err != nil {
		return nil, err
	}
	if ag.dropGoCache != nil {
		ag.dropGoCache()
	}
	ag.GoCache, ag.dropGoCache, ag.ModCache, ag.Objects = "", nil, "", nil
	ag.walks, ag.Runtime = true, SandboxDocker
	ag.Model, ag.OnCost = w.r.QA.Model, w.shown.trail.addCost
	ag.Review = walkPrompt(w.r, w.app.desk)
	return ag, nil
}
