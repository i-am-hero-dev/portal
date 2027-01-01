package temporal

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	sdktemporal "go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
)

const (
	readListActivity   = "secscan.read_list"
	readCommitActivity = "secscan.read_commit"
	readMoveActivity   = "secscan.read_move"

	// modelVersion: a model reads the commits after the rules.
	modelVersion = "a-model-reads-too"
	// readFor is how long one commit may take: six questions, each asked up to three times.
	readFor = 40 * time.Minute
	// named is how many commits of one reason a problem names.
	named = 5
)

// maxReads is how many commits one scan gives to a model: a limit of the reviews is
// optional, and a scan after a long time could cost a lot without one.
var maxReads = 200

// maxLooks is how many commits it goes through, also without a question: each is a step in
// the history of the workflow, which has a limit.
var maxLooks = 5000

// errNoModel: the waiter was started without the key of the models since the scan began.
var errNoModel = sdktemporal.NewApplicationError("this waiter cannot ask a model", "NoModel")

// room is what is left of the numbers of one scan.
type room struct{ asks, looks int }

// unread is why some commits were not read by a model.
type unread struct {
	why  string
	shas []string
}

// read lets a model read the new commits of every repo, after the rules. Its checkpoints are
// its own, so neither part waits for the other.
func (s *scan) read(ctx workflow.Context, plan *secscan.Plan, pinned []secscan.Range, errs []error) *model.ReadResult {
	res, left, stopped := &model.ReadResult{}, room{asks: maxReads, looks: maxLooks}, ""
	for i, repo := range plan.Repos {
		var p *model.Problem
		err := errs[i]
		if err == nil {
			g := pinned[i]
			g.Offs, g.ReadOffs = plan.Offs, plan.ReadOffs
			p, err = s.readRepo(ctx, &g, plan.At, res, &left, &stopped)
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil { // its text may hold an answer of GitHub, so it stays in the log
			workflow.GetLogger(ctx).Warn("repo not read by a model", "repo", repo, "error", err)
			p = &model.Problem{Repo: repo, Why: "reading it failed; the next scan tries again"}
			if !workflow.Now(ctx).Before(s.until) {
				p.Why = "there was no time left to read it; the next scan tries again"
			}
		}
		if p != nil {
			res.Problems = append(res.Problems, *p)
		}
	}
	return res
}

// readRepo is repo for the model. stopped is set when no other commit may be read either.
func (s *scan) readRepo(ctx workflow.Context, pinned *secscan.Range, since time.Time, res *model.ReadResult, left *room, stopped *string) (*model.Problem, error) {
	r := *pinned
	if r.Problem == "" {
		r = secscan.Range{}
		if err := s.step(ctx, readListActivity, *pinned, &r); err != nil {
			return nil, err
		}
	}
	if r.Problem != "" {
		return problemOf(&r), nil
	}
	var not []unread
	for i, sha := range r.SHAs {
		if *stopped == "" && left.asks == 0 {
			*stopped = "a model reads " + strconv.Itoa(maxReads) + " commits in one scan at most; the next scan goes on"
		}
		if *stopped == "" && left.looks == 0 {
			*stopped = "one scan goes through " + strconv.Itoa(maxLooks) + " commits at most"
		}
		if *stopped != "" {
			r.Problem = leftOver(not, len(r.SHAs)-i, *stopped)
			return problemOf(&r), nil
		}
		left.looks--
		var out secscan.ReadResult
		a := secscan.ReadInput{Repo: r.Repo, SHA: sha, From: r.From, Offs: r.Offs, ReadOffs: r.ReadOffs, Since: since}
		if err := s.step(workflow.WithStartToCloseTimeout(ctx, readFor), readCommitActivity, a, &out); err != nil {
			if ctx.Err() == nil { // the next commit would only wait as long for the same
				*stopped = "asking a model failed; the next scan tries again"
			}
			return nil, err
		}
		res.Found += out.Found
		if out.Asked { // one that costs nothing must not take the turn of those behind it
			left.asks--
		}
		switch {
		case out.Stop:
			*stopped = out.Why
			r.Problem = leftOver(not, len(r.SHAs)-i, out.Why)
			return problemOf(&r), nil
		case out.Why == "":
			res.Commits++
		default:
			at := slices.IndexFunc(not, func(u unread) bool { return u.why == out.Why })
			if at < 0 {
				not, at = append(not, unread{why: out.Why}), len(not)
			}
			not[at].shas = append(not[at].shas, sha[:min(8, len(sha))])
		}
	}
	r.SHAs = nil
	if len(not) == 0 {
		return nil, s.step(ctx, readMoveActivity, r, nil)
	}
	r.Problem = said(not)
	var asked secscan.Range
	if err := s.step(ctx, lastingActivity, r, &asked); err != nil {
		workflow.GetLogger(ctx).Warn("not known whether the head is in the branch", "repo", r.Repo, "error", err)
		return problemOf(&r), nil // without a way to go on
	}
	return problemOf(&asked), nil
}

// leftOver also names the commits before that no model could read.
func leftOver(not []unread, n int, why string) string {
	out := strconv.Itoa(n) + " new commits not read by a model: " + why
	if n == 1 {
		out = "1 new commit not read by a model: " + why
	}
	if len(not) > 0 {
		out += ". Also " + said(not)
	}
	return out
}

// said names the commits that no model read, by reason.
func said(not []unread) string {
	var out []string
	for _, u := range not {
		names := strings.Join(u.shas[:min(named, len(u.shas))], ", ")
		if more := len(u.shas) - named; more > 0 {
			names += " and " + strconv.Itoa(more) + " more"
		}
		out = append(out, names+": "+u.why)
	}
	return "not read by a model: " + strings.Join(out, "; ")
}

// ReadList lists the commits of a pinned repo that no model read yet.
func (a *Activities) ReadList(ctx context.Context, in secscan.Input, pinned secscan.Range) (*secscan.Range, error) { //nolint:gocritic // an activity takes values
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return nil, err
	}
	if a.Reader == nil {
		return nil, errNoModel
	}
	r, err := a.Reader.List(ctx, in, id, &pinned, lastTry(ctx))
	return r, later(err)
}

// ReadCommit lets a model read one commit.
func (a *Activities) ReadCommit(ctx context.Context, in secscan.Input, c secscan.ReadInput) (*secscan.ReadResult, error) {
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return nil, err
	}
	if a.Reader == nil {
		return nil, errNoModel
	}
	r, err := a.Reader.Commit(ctx, in, id, &c, lastTry(ctx))
	if errors.Is(err, secscan.ErrKey) { // only another configuration of the waiter helps
		return nil, sdktemporal.NewNonRetryableApplicationError(err.Error(), keyError, err)
	}
	return r, later(err)
}

// ReadMove sets the checkpoint of what a model read.
func (a *Activities) ReadMove(ctx context.Context, in secscan.Input, r secscan.Range) error { //nolint:gocritic // an activity takes values
	ctx, id, err := enter(ctx, in)
	if err != nil {
		return err
	}
	if a.Reader == nil {
		return errNoModel
	}
	return a.Reader.Move(ctx, id, &r)
}
