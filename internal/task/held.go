package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Errors of putting a task on hold and lifting it.
var (
	ErrHoldKind     = errx.Validation("hold kind must be one of deploy, prod_window, task, decision, other; for a question to the owner use ask_owner, which holds the task by itself")
	ErrHoldText     = errx.Validation("say in reason what the task waits for (one line, max 200 characters)")
	ErrHoldUntil    = errx.Validation("a prod_window hold needs until: the time in the future when the measurement ends")
	ErrHoldCommit   = errx.Validation("a deploy hold needs ref: the commit that has to be live, 7 to 40 hex characters")
	ErrHoldTask     = errx.Validation("a task hold needs ref: the key of another task that is still open")
	ErrHoldDecision = errx.Validation("a decision hold needs ref: the full id of a comment of type decision on this task, or the id of a question such as Q3, that has no answer yet. When the answer is there already, go on with it. When a question has the comment in its positions, name the question")
	ErrHoldNoKind   = errx.Validation("a hold of an agent needs hold_kind: decision (with hold_ref: the question, or the id of the decision comment that waits, from get_task with comments true), deploy, prod_window, task or other")
	ErrHoldClosed   = errx.Validation("a done, cancelled or someday task cannot be put on hold")
	ErrHoldBoth     = errx.Validation("put the task on hold or lift the hold, not both in one call")
	ErrLiftLine     = errx.Validation("lift_hold needs one line that says why the task no longer waits (max 500 characters)")
	ErrLiftNotHeld  = errx.Validation("the task is not on hold: there is nothing to lift")
)

// HoldInput puts a task on hold by hand. It replaces an earlier such hold.
type HoldInput struct {
	Kind  string // model.HeldDeploy, HeldWindow, HeldTask, HeldDecision or HeldOther; an agent names it
	Ref   string // a commit, a task key, a comment or a question
	Text  string // what it waits for
	Until string // a date as in UpdateInput.DeferUntil; the hold ends by itself then
}

// Holds says what tasks wait for.
type Holds interface {
	// Holds reads the reasons of all tasks given together, in a fixed number
	// of queries. Only the ID, the status and its history are used of the tasks; without the history a hold that a back asked for is found only once the task is on hold. A task that waits
	// for nothing is not in the map.
	Holds(ctx context.Context, tasks []*model.Task) (map[bson.ObjectID]*Held, error)
}

// Decisions reads what models said about decisions.
type Decisions interface {
	// Decisions returns the comments of type decision of each task, the oldest first, in
	// one query.
	Decisions(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID][]*model.Comment, error)
}

// Held is what one task waits for.
type Held struct {
	// Reasons put the task on hold; empty when it is not.
	Reasons []model.HeldReason
	// Review is what a task in review with an ok verdict still waits for before
	// it can be closed; nil when nothing, or when newer commits were reported.
	Review *model.ReviewWait
}

// Standing says how far a task in review or on hold has got.
type Standing struct {
	// Verdict is the newest one that counts, "" when there is none. Unreviewed:
	// the work was handed over again since.
	Verdict    string
	VerdictAt  time.Time
	Unreviewed bool
	// SHA is the commit it is about: the one it names, else the last one that was
	// reported before it. Live says whether that is on production, nil when the
	// delivery record does not know the commit.
	SHA  string
	Live *bool
	// OpenQuestions wait for the owner.
	OpenQuestions int
	// Unanswered are the ids of the @manual and @prod scenarios without a result.
	Unanswered []string
	// ChangedAt is the last change of the task, or its newest report or verdict.
	ChangedAt time.Time
}

// Standings says how far tasks have got.
type Standings interface {
	// Standings reads all tasks given together, in three queries. Only their IDs
	// are used. A task the caller may not see is not in the map.
	Standings(ctx context.Context, tasks []*model.Task) (map[bson.ObjectID]*Standing, error)
}

// HoldTimer makes the hub look at a task again when its hold ends by date.
type HoldTimer interface {
	HoldEnds(ctx context.Context, tenantID string, taskID bson.ObjectID, at time.Time) error
}

// CommitStates tells which commits of tasks are on production.
type CommitStates interface {
	// CommitsLive answers for each task and each of its commits given: true
	// when live, false when it is known and not live. A commit nobody has
	// seen is missing.
	CommitsLive(ctx context.Context, shas map[bson.ObjectID][]string) (map[bson.ObjectID]map[string]bool, error)
	OpenPulls
}

// CommitRepos knows the repos of the commits of a task: full id to owner/name.
type CommitRepos interface {
	CommitRepos(ctx context.Context, taskID bson.ObjectID) (map[string]string, error)
}

// OpenPulls tells which pull requests of tasks are open. An error does not say
// that there is none.
type OpenPulls interface {
	// OpenPulls answers with one query. A task without one is missing.
	OpenPulls(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID][]OpenPull, error)
}

// PullStates is what closing a task and its production checks ask about its pull
// requests.
type PullStates interface {
	OpenPulls
	// AwaitsDeploy: one is open, or merged and not on production yet. False for a
	// task without any.
	AwaitsDeploy(ctx context.Context, taskID bson.ObjectID) (bool, error)
	// ToDeploy are the merged ones that are not on production yet, in a repo that is
	// deployed: closing the task waits for them, a library waits for nothing.
	ToDeploy(ctx context.Context, taskID bson.ObjectID) ([]OpenPull, error)
}

// OpenPull is a pull request of a task that is neither merged nor closed.
type OpenPull struct {
	Repo   string
	Number int
	// Head is the last commit. The ok of a review has to be about it when Own: the
	// pull request comes from the branch of the task, not from one that names it.
	Head string
	Own  bool
}

// Name says which pull request it is: a task can have the same number in two repos.
func (p *OpenPull) Name() string { return (&model.PullRef{Repo: p.Repo, Number: p.Number}).String() }

// PullNames are the names of pulls.
func PullNames(pulls []OpenPull) []string {
	out := make([]string, len(pulls))
	for i := range pulls {
		out[i] = pulls[i].Name()
	}
	return out
}
