package runnercli

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// autoRun is an auto run's work as a graph (HERO-285): the agent, then
// verify, then back to the agent with the failed output while errors keep
// falling. ok=false means the first start failed and was already reported.
// why is set when the run ends with verify still red.
type autoRun struct {
	l        *Loop
	r        *proto.Run
	ws       *Workspace
	f        Folders
	ep       HostEndpoint
	session  string
	rcs      []*Recipe
	skills   []runSkill // HERO-314
	secrets  map[string]string
	ship     *LogShipper
	report   func(string, *int) (*proto.ReportReply, error)
	stopPrep func()
	// step tells the hub where the run is (HERO-285); nil in tests.
	step func(string)
	fail     func(string)
	log      *zap.Logger
}

func (a *autoRun) run(ctx context.Context) (exit int, why string, ok bool) {
	v := &verifier{CacheDir: filepath.Join(a.l.Cfg.DataDir, "verify-cache"), ModCache: goModCache(ctx), RunID: a.r.ID}
	if a.ship != nil {
		v.Out = a.ship.Write
	}
	plans, err := a.plans(ctx, v)
	if err != nil {
		a.fail("verify cannot start: " + err.Error())
		return 0, "", false
	}
	maxTries := maxTriesOf(plans)
	started := false
	var errs []int // verify error counts, for the run line
	steps := autoSteps{
		maxTries: maxTries, hasPlans: len(plans) > 0,
		agent: func(ctx context.Context, try int, feedback string) (int, error) {
			a.setStep(stepAgent(try, maxTries, errs))
			if feedback != "" {
				feedback = feedbackPrompt(a.r.TaskKey, try, maxTries, feedback)
				v.say("── agent try %d of at most %d: fixing what verify found\n", try, maxTries)
			}
			done, stop, serr := a.l.startAgent(ctx, a.r, a.ws, a.f, a.ep, a.session, a.rcs, a.skills, a.secrets, a.ship, feedback)
			if serr != nil {
				if !started {
					return 0, serr
				}
				a.log.Warn("restart the agent", zap.Int("try", try), zap.Error(serr))
				return -1, nil
			}
			if !started {
				started = true
				if !a.running(ctx, stop, done) {
					return -1, errRunEnded
				}
			}
			return a.l.watch(ctx, done, stop, func() string { return model.RunRunning }, nil, a.report, a.log), nil
		},
		verify: func(ctx context.Context) (VerifyResult, error) {
			a.setStep(stepVerify(len(errs)+1, errs, nil))
			res, verr := a.beatDuring(ctx, func(ctx context.Context) (VerifyResult, error) { return verifyAll(ctx, v, plans) })
			if verr == nil {
				if !res.Pass {
					errs = append(errs, res.Errors)
				}
				a.setStep(stepVerify(len(errs), errs, &res.Pass))
			}
			return res, verr
		},
	}
	g, err := autoGraph(steps)
	if err == nil {
		var s autoState
		s, _, err = g.Run(ctx, autoState{})
		exit, why = s.Exit, s.Why
	}
	// The screenshots of the last verify go to the task, green or red, so
	// the reviewer sees what the browser saw (HERO-303).
	if ctx.Err() == nil {
		a.sendShots(ctx, v.Shots)
	}
	switch {
	case err != nil && !started:
		a.log.Error("start the work", zap.Error(err))
		a.fail("could not start: " + err.Error())
		return 0, "", false
	case errors.Is(err, errRunEnded), errors.Is(err, errRunStopped):
		return -1, "", true
	case err != nil:
		a.log.Error("auto run", zap.Error(err))
		return -1, trimReason("verify could not run: " + err.Error()), true
	}
	if why != "" {
		exit = 1 // red verify: no hand-over to review
	}
	return exit, why, true
}

var errRunEnded = errors.New("the hub ended the run while it started")

// running reports the first start as running; false when the hub already
// ended the run (the agent is then stopped).
func (a *autoRun) running(ctx context.Context, stop func(), done <-chan error) bool {
	a.stopPrep()
	if _, err := a.report(model.RunRunning, nil); err != nil {
		if errors.Is(err, ErrRunGone) || ctx.Err() != nil {
			a.log.Warn("run ended while it started", zap.Error(err))
			stop()
			<-done
			return false
		}
		a.log.Warn("report running", zap.Error(err))
	}
	return true
}

// plans resolves the verify plan of every repo folder of the run, with
// the templates from the hub (or its cached copy, HERO-285 S9).
func (a *autoRun) plans(ctx context.Context, v *verifier) ([]*VerifyPlan, error) {
	if len(a.f.Repos) == 0 && len(a.skills) == 0 {
		return nil, nil
	}
	hub, _ := a.l.Hub.(templateFetcher) // test hubs have none: built-ins
	project := projectOfKey(a.r.TaskKey)
	tpls, warn := loadTemplates(ctx, hub, project, templateCacheFile(a.l.Cfg.DataDir, project))
	if warn != "" {
		a.log.Warn("verify templates", zap.String("why", warn))
		v.say("── %s\n", warn)
	}
	var out []*VerifyPlan
	for _, folder := range a.f.Repos {
		var rc *Recipe
		for _, c := range a.rcs {
			if c.Folder == folder {
				rc = c
			}
		}
		if a.r.Template != "" {
			if err := checkTagStack(a.r.Template, folder); err != nil {
				return nil, err
			}
		}
		p, err := planVerify(withTagTemplate(rc, a.r.Template), folder, tpls)
		if err != nil {
			return nil, err
		}
		if p != nil && a.r.Template != "" {
			p.Source = "task tag"
		}
		if p != nil {
			if fo, ferr := a.ws.Reg.Find(folder); ferr == nil && fo.Kind == KindClone {
				p.Checkout = fo.Checkout
			}
			out = append(out, p)
		}
	}
	sp, err := skillPlans(ctx, v.CacheDir, a.r.ID, a.skills, outDir(a.f), tpls)
	if err != nil {
		return nil, err
	}
	return append(out, sp...), nil
}

// verifyAll runs every plan; red if any is red.
func verifyAll(ctx context.Context, v *verifier, plans []*VerifyPlan) (VerifyResult, error) {
	all := VerifyResult{Pass: true}
	var rep strings.Builder
	v.Shots = nil // the screenshots of this verify only
	for _, p := range plans {
		res, err := v.run(ctx, p)
		if err != nil {
			return all, err
		}
		if !res.Pass {
			all.Pass = false
			all.Errors += res.Errors
			rep.WriteString(res.Report)
		}
	}
	all.Report = rep.String()
	if all.Pass {
		v.say("── verify green\n")
	} else {
		v.say("── verify red: %d error(s)\n", all.Errors)
	}
	return all, nil
}

// goModCache is the host's Go module cache ("" without Go on the host).
func goModCache(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "go", "env", "GOMODCACHE").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// maxTriesOf is the smallest max_tries of the plans (the default without
// plans). A recipe may go above the default: starting the min from the
// default capped every recipe at 6 (HERO-285 review).
func maxTriesOf(plans []*VerifyPlan) int {
	if len(plans) == 0 {
		return defaultMaxTries
	}
	n := plans[0].MaxTries
	for _, p := range plans[1:] {
		n = min(n, p.MaxTries)
	}
	return n
}

// setStep records the run's step; the next heartbeat carries it.
func (a *autoRun) setStep(s string) {
	if a.step != nil {
		a.step(s)
	}
}
