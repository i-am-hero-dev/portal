package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/gitsha"
)

// check@v2 is an automatic review of one commit: a fresh clone at that commit,
// one read-only session of the model the hub picked, its verdict to the hub.
// It has no steps to choose and shares nothing with the task's own run, which
// may be going on in runs/<TASK> at the same time, so it is not a pipeline graph.
//
// The hub hears a verdict or a reason, never "ok" from a review that broke.
func init() {
	pipelines[model.ReviewPipeline] = pipelineFunc(func(context.Context, autoSteps) (autoState, error) {
		return autoState{}, errors.New(model.ReviewPipeline + " came without a commit to review")
	})
}

// reviewsDir holds the clones of the reviews that run now.
const reviewsDir = "reviews"

// reviewModel is a Claude model id: it becomes an argument of the CLI.
var reviewModel = regexp.MustCompile(`^claude-[a-z0-9.-]{1,60}$`)

func checkReviewJob(r *proto.Run) error {
	j := r.Review
	if !validRepoName(j.Repo) || !gitsha.Full(j.SHA) || !runIDRe.MatchString(r.ID) {
		return errors.New("bad review: it needs a repo and a full commit hash")
	}
	for _, c := range j.Commits {
		if !gitsha.Full(c) {
			return fmt.Errorf("bad review: %q is not a full commit hash", clip(c, 60))
		}
	}
	if !reviewModel.MatchString(j.Model) {
		return fmt.Errorf("this runner has no reviewer %q", clip(j.Model, 60))
	}
	return nil
}

// workReview runs a check@v2 run from its folder to its verdict.
func (l *Loop) workReview(ctx context.Context, r *proto.Run) {
	log := l.Log.With(zap.String("run", r.ID), zap.String("task", r.TaskKey), zap.String("review", r.Review.SHA))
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
	err := checkReviewJob(r)
	var ep HostEndpoint
	if err == nil {
		ep, err = l.endpoint(r)
	}
	if runIDRe.MatchString(r.ID) { // it names the folders
		defer l.cleanReview(rctx, r.ID, log)
	}
	if err == nil {
		if _, perr := report(model.RunPreparing, nil); perr != nil {
			log.Warn("report preparing", zap.Error(perr)) // the hub gives the run to another lease
			return
		}
		if merr := markOwnRun(l.Cfg.DataDir, r.ID); merr != nil {
			log.Warn("write the run down: a crash would leave its containers", zap.Error(merr))
		}
		c := &commitReview{l: l, r: r, ep: ep, shown: shown, report: report, log: log}
		err = c.run(ctx)
	}
	exit, why := 0, ""
	if err != nil {
		log.Warn("the review gave no verdict", zap.Error(err))
		exit, why = -1, err.Error()
	}
	shown.trail.closeOpen("stopped")
	l.reportExit(rctx, r.ID, report, exit, why, shown.getStep(), shown.trail.list(), log)
}

// cleanReview removes everything the review left on this disk.
func (l *Loop) cleanReview(ctx context.Context, runID string, log *zap.Logger) {
	for _, d := range []string{filepath.Join(l.Cfg.DataDir, reviewsDir, runID), l.configDir(runID), l.configDir(runID) + ".settings"} {
		if err := os.RemoveAll(d); err != nil {
			log.Error("remove a review's folder", zap.String("folder", d), zap.Error(err))
		}
	}
	if _, err := l.Hub.Report(ctx, runID, &proto.Report{State: model.RunCleaned}); err != nil && !runEnded(err) {
		log.Warn("report cleaned", zap.Error(err))
	}
}

// commitReview is one review at work.
type commitReview struct {
	l      *Loop
	r      *proto.Run
	ep     HostEndpoint
	shown  *reported
	report func(string, *int) (*proto.ReportReply, error)
	log    *zap.Logger
}

func (c *commitReview) run(ctx context.Context) error {
	hub, ok := c.l.Hub.(reviewPoster)
	if !ok {
		return errors.New("the hub takes no reviews")
	}
	ctx, stopPrep := c.l.beatPreparing(ctx, c.report, c.log)
	defer stopPrep()
	c.shown.setStep(c.r.Review.Kind + " review of " + c.r.Review.SHA[:8])
	c.shown.trail.begin("review")
	src, err := c.l.workspace().prepareCommit(ctx, c.r)
	if err != nil {
		return fmt.Errorf("could not prepare: %w", err)
	}
	ship, stopShip := c.l.startLog(ctx, c.r, c.ep, nil, c.log)
	defer stopShip()
	session := newUUID()
	c.shown.setSession(session)
	ws := c.l.workspace()
	limit := c.l.newLimitWait(c.shown, c.report, c.log)
	exit, err := limit.run(ctx, func(goOn string) (int, error) {
		ag, aerr := c.l.agentRun(ctx, c.r, ws, Folders{Repos: []string{src.Dir}}, c.ep, session, nil, nil, nil, ship, "")
		if aerr != nil {
			return -1, aerr
		}
		ag.OnCost, ag.Model = c.shown.trail.addCost, c.r.Review.Model
		ag.Review, ag.GoOn = commitPrompt(c.r, src), goOn
		done, stop, aerr := c.l.launch(ctx, ag)
		if aerr != nil {
			return -1, fmt.Errorf("start the reviewer: %w", aerr)
		}
		stopPrep()
		if _, aerr = c.report(model.RunRunning, nil); runEnded(aerr) {
			stop()
			<-done
			return -1, errors.New("the run ended while the review started")
		}
		done, away := noteAway(done)
		code := c.l.watch(ctx, done, stop, func() string { return model.RunRunning }, nil, c.report, c.log)
		if ctx.Err() != nil {
			return code, ctx.Err()
		}
		return code, away()
	})
	if err != nil {
		return err
	}
	res, err := readVerdict(src.Notes)
	if err != nil {
		return fmt.Errorf("reviewer exited %d: %w", exit, err)
	}
	c.shown.trail.end(len(res.Back) == 0, reviewResultText(res))
	if err = hub.PostReview(ctx, c.r.ID, commitVerdict(c.r.Review, src, res)); err != nil {
		return fmt.Errorf("post the verdict: %w", err)
	}
	return nil
}

// readVerdict reads what the reviewer wrote. "No findings" has to be said: a file
// without the list, or an empty list without a summary, is a review that broke off.
func readVerdict(notes string) (ReviewResult, error) {
	data, err := readReviewFile(notes)
	if err != nil {
		return ReviewResult{}, err
	}
	res, err := parseReview(data)
	if err != nil {
		return res, err
	}
	var said struct{ Findings *[]json.RawMessage }
	if err = json.Unmarshal(data, &said); err != nil || said.Findings == nil || (len(*said.Findings) == 0 && res.Summary == "") {
		return ReviewResult{}, errors.New("the review has no list of findings or no summary")
	}
	return res, nil
}

// maxPoints is how many points the hub stores with one review.
const maxPoints = 20

// commitVerdict is the reviewer's findings as the review the hub stores.
func commitVerdict(j *proto.ReviewJob, src *commitSource, res ReviewResult) *proto.RunReview {
	if res.Summary == "" {
		res.Summary = "Findings in " + j.SHA[:8] + "."
	}
	rv := checkVerdict(res, "")
	rv.Checked = append([]string{"code: " + src.What + " in " + j.Repo}, res.Checked...)
	rv.NotChecked = []string{"the project's own checks: this review only reads the change"}
	return rv
}

// sweepReviews removes the clones a crash left; called before the first lease.
func sweepReviews(dataDir string) error {
	if err := os.RemoveAll(filepath.Join(dataDir, reviewsDir)); err != nil {
		return fmt.Errorf("remove the review folders of an earlier runner: %w", err)
	}
	return nil
}

// oneLine keeps a hub text in one bounded line.
func oneLine(s string, n int) string { return clip(strings.Join(strings.Fields(s), " "), n) }
