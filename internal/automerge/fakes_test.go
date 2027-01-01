package automerge

import (
	"context"
	"errors"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
)

// fakeRepo is GitHub for one PR: it counts merges and can be told to refuse.
type fakeRepo struct {
	pr       PRState
	prErr    error
	checks   []Check
	merges   []string
	mergeErr error
	commits  []Commit
	said     Message
	during   func() // runs while GitHub merges
	lost     error  // GitHub merges, or not, but its answer does not come
	listing  func() // runs while GitHub lists the commits
	rules    prpolicy.Policy
	rulesErr error
	// labelled are the labels put on, each time the label was not there: GitHub starts a
	// run for these only. labelFail happens after the label is on, labelDown before.
	labelled             []string
	labelFail, labelDown error
	puts                 []string // every label that was put on, by name
	// reading runs before the pull request is read, unlabelling before a label goes,
	// labelling before the answer that it is on; once.
	reading, unlabelling, labelling func()
	unlabelErr                      error
	// logs are those of the jobs. rerunDown: the call was not made, rerunLost: its answer
	// did not come. rerunning runs before it, once.
	logs                         map[int64]string
	logErr, rerunDown, rerunLost error
	reran                        []int64
	rerunning                    func()
	saidRuns
	listedRuns
	workflowFiles
}

func (r *fakeRepo) Rules(context.Context) (prpolicy.Policy, error) { return r.rules, r.rulesErr }

func (r *fakeRepo) PullRequest(context.Context, int) (PRState, error) {
	runHook(&r.reading)
	return r.pr, r.prErr
}
func (r *fakeRepo) CheckRuns(context.Context, string) ([]Check, int, error) {
	return r.checks, len(r.checks), nil
}

func (r *fakeRepo) Merge(_ context.Context, _ int, sha string, msg Message) (string, error) {
	if r.mergeErr != nil {
		return "", r.mergeErr
	}
	r.merges, r.said = append(r.merges, sha), msg
	r.pr.Merged, r.pr.Open, r.pr.MergeSHA = true, false, squashSHA // GitHub now reports it merged
	if r.during != nil {
		r.during()
	}
	if r.lost != nil {
		return "", r.lost
	}
	return squashSHA, nil
}

// squashSHA is the commit that a merge makes.
const squashSHA = "9999999999999999999999999999999999999999"

type fakeGitHub struct {
	mu      sync.Mutex
	repo    *fakeRepo
	opened  int
	openErr error
}

func (g *fakeGitHub) Open(_ context.Context, _ string, _ bson.ObjectID, _ string) (Repo, error) {
	g.mu.Lock()
	g.opened++
	g.mu.Unlock()
	if g.openErr != nil {
		return nil, g.openErr
	}
	return g.repo, nil
}

// fakeTasks keeps one task and what was done to it.
type fakeTasks struct {
	mu       sync.Mutex
	task     *taskmodel.Task
	comments []string
	blockers []string // the comments of that type, which are in comments too
	failNext int      // the next this many Comment calls fail
	moves    []string
	moving   func()  // runs while the task is moved
	racing   func()  // runs between the check of a move and its write, which then fails once
	saying   func()  // runs while a comment is written
	refuse   []error // what the next moves fail with
	closing  string  // the status somebody gives the task just before a move
}

func (f *fakeTasks) Get(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	c := *f.task
	return &c, nil
}

func (f *fakeTasks) Comment(ctx context.Context, _ bson.ObjectID, body string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if then := f.saying; then != nil {
		f.saying = nil
		then()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext > 0 {
		f.failNext--
		return errors.New("comment: 502")
	}
	f.comments = append(f.comments, body)
	return nil
}

func (f *fakeTasks) MoveStatus(ctx context.Context, seen *taskmodel.Task, to string) (bool, error) {
	return f.MoveFor(ctx, seen, to, "", func(context.Context) (bool, error) { return true, nil })
}

func (f *fakeTasks) MoveFor(ctx context.Context, seen *taskmodel.Task, to, key string, still func(context.Context) (bool, error)) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if then := f.moving; then != nil {
		f.moving = nil
		then()
	}
	if ok, err := still(ctx); err != nil || !ok {
		return false, err
	}
	if then := f.racing; then != nil { // somebody saved the task first: the next try
		f.racing = nil
		then()
		return f.MoveFor(ctx, seen, to, key, still)
	}
	if len(f.refuse) > 0 {
		err := f.refuse[0]
		f.refuse = f.refuse[1:]
		return false, err
	}
	if f.closing != "" { // the owner is faster
		f.task.Status = f.closing
	}
	if f.task.MovedSince(seen) {
		return false, nil
	}
	f.moves = append(f.moves, to)
	f.task.StatusHistory = append(f.task.StatusHistory, taskmodel.StatusChange{From: f.task.Status, To: to, ChangedBy: model.AutoMergeActor, MovedFor: key})
	f.task.Status = to
	return true, nil
}

type fakeSettings struct{ on bool }

func (s fakeSettings) Enabled(context.Context, bson.ObjectID) (bool, error) { return s.on, nil }
func (s fakeSettings) Repos(context.Context, bson.ObjectID) ([]string, error) {
	return []string{"alice/portal"}, nil
}

func (s fakeSettings) RequiredChecks(context.Context, bson.ObjectID) ([]string, error) {
	return nil, nil
}

type fakeRuns struct{ prs []RunPR }

func (r fakeRuns) PRs(context.Context, bson.ObjectID) ([]RunPR, error) { return r.prs, nil }

func (r *fakeRepo) PullState(ctx context.Context, number int) (PRState, error) {
	return r.PullRequest(ctx, number)
}

func (f *fakeTasks) MoveForConflict(ctx context.Context, seen *taskmodel.Task, key string, still func(context.Context) (bool, error)) (bool, error) {
	moved, err := f.MoveFor(ctx, seen, taskmodel.StatusInProgress, key, still)
	if moved {
		f.task.StatusHistory[len(f.task.StatusHistory)-1].ConflictBack = true
	}
	return moved, err
}
