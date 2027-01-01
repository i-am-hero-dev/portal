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

// autoRun is an auto run's work as a graph: the agent, then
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
	unserved bool // only the conflict is to be solved (unserved.go)
	skills   []runSkill
	secrets  map[string]string
	ship     *LogShipper
	report   func(string, *int) (*proto.ReportReply, error)
	stopPrep func()
	// step tells the hub where the run is; nil in tests.
	step func(string)
	// trail is the same as data, per node pass; nil in tests.
	trail   *stepTrail
	atLimit limitWait // how a step waits for a usage limit
	// reviews are review@v1's rounds, attached to the task as review.md.
	reviews []ReviewResult
	fail    func(string)
	log     *zap.Logger
}

func (a *autoRun) run(ctx context.Context) (exit int, why string, ok bool) {
	v := &verifier{CacheDir: filepath.Join(a.l.Cfg.DataDir, "verify-cache"), ModCache: goModCache(ctx), RunID: a.r.ID, Runtime: a.l.Cfg.SandboxRuntime(), Avoid: a.l.hostsToAvoid(a.r)}
	// Verify output also goes to the local run log, readable on the runner.
	local := newLocalAgentLog(a.l.Cfg.DataDir, a.r.TaskKey, a.r.ID, a.log)
	v.Out = func(text string) { a.ship.Write(text); local.Write(text) }
	name, plans, err := a.graph(ctx, v)
	if err != nil {
		a.fail("verify cannot start: " + err.Error())
		return 0, "", false
	}
	p, err := lookupPipeline(name)
	if err != nil {
		a.fail(err.Error())
		return 0, "", false
	}
	a.log.Info("pipeline", zap.String("name", name))
	started := false
	if isCheck(name) {
		// No agent will report the run as running: say it here.
		if !a.checkRunning() {
			return -1, "", true
		}
		started = true
	}
	var errs []int // verify error counts, for the run line
	s, err := p.Run(ctx, a.steps(v, plans, &started, &errs))
	exit, why = s.Exit, s.Why
	// The screenshots of the last verify go to the task, green or red, so
	// the reviewer sees what the browser saw.
	if ctx.Err() == nil {
		a.sendShots(ctx, v.Shots)
		a.sendReview(ctx, s.Open)
		if isCheck(name) {
			a.postCheckReview(ctx, s.Why)
		}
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
		return -1, brokenOff(err), true
	}
	exit, why = a.ended(exit, why)
	return exit, why, true
}

// steps are the run's two step bodies for the pipeline: start (or restart)
// the agent with the feedback of a red verify, and verify every plan. They
// keep the run plumbing (hub reports, the log, the run line) out of the
// pipeline. started tells run whether the first agent start happened; errs
// collects verify error counts for the run line.
func (a *autoRun) steps(v *verifier, plans []*VerifyPlan, started *bool, errs *[]int) autoSteps {
	maxTries := maxTriesOf(plans)
	return autoSteps{
		maxTries: maxTries, hasPlans: len(plans) > 0,
		agent: func(ctx context.Context, try int, feedback string, fromReview bool) (int, error) {
			a.setStep(stepAgent(try, maxTries, *errs))
			a.trail.begin("agent")
			exit, err := a.agentTry(ctx, v, try, maxTries, feedback, fromReview, started)
			if err != nil {
				a.trail.end(false, agentBroke(err))
			} else {
				a.trail.end(exit == 0, agentResult(exit))
			}
			return exit, err
		},
		verify: func(ctx context.Context) (VerifyResult, error) {
			a.setStep(stepVerify(len(*errs)+1, *errs, nil))
			a.trail.begin("verify")
			res, verr := a.beatDuring(ctx, func(ctx context.Context) (VerifyResult, error) { return verifyAll(ctx, v, plans) })
			if verr != nil {
				a.trail.end(false, "error")
				return res, verr
			}
			if !res.Pass {
				*errs = append(*errs, res.Errors)
			}
			a.trail.end(res.Pass, verifyResult(res))
			a.setStep(stepVerify(len(*errs), *errs, &res.Pass))
			return res, nil
		},
		review: a.reviewStep,
	}
}

var errRunEnded = errors.New("the hub ended the run while it started")

// running reports the first start as running; false when the hub already
// ended the run (the agent is then stopped).
func (a *autoRun) running(ctx context.Context, stop func(), done <-chan error) bool {
	a.stopPrep()
	if _, err := a.report(model.RunRunning, nil); err != nil {
		if runEnded(err) || ctx.Err() != nil {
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
// the templates from the hub (or its cached copy).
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
			p.TierTests = a.r.TierTests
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
// default capped every recipe at 6.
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
