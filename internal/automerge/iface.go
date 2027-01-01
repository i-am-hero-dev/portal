package automerge

import (
	"context"
	"errors"
	"io"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/prci/runsays"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Errors the GitHub side maps its failures to.
var (
	// ErrMergeRefused: GitHub would not merge now (not mergeable, or the
	// head or the base moved since the gate looked). All is judged again at once.
	ErrMergeRefused = errors.New("github refused the merge")
	// ErrLabelRefused: GitHub does not let the App change the labels.
	ErrLabelRefused = errors.New("github refused to change the label")
	// ErrLabelNotAsked: GitHub took no call, so the label is as it was.
	ErrLabelNotAsked = errors.New("the label was not changed")
	// ErrRerunRefused: GitHub does not let the App run the job again.
	ErrRerunRefused = errors.New("github refused to run the job again")
	// ErrRerunNotAsked: nothing was started, for GitHub could not be read, or the run that
	// the job is part of is not over.
	ErrRerunNotAsked = errors.New("the job was not started again")
	// ErrNoLog: GitHub has no log of the job for the App, and will have none.
	ErrNoLog = errors.New("github does not give the log of the job")
	// ErrLogMissing: there is no log. Right after the end of a job it may still come.
	ErrLogMissing = errors.New("github has no log of the job yet")
	// ErrNoAccess: the iamhero GitHub App cannot act in the repo (not
	// installed, not bound to the tenant, or it lacks permissions).
	ErrNoAccess = errors.New("the iamhero GitHub App cannot merge in this repo")
)

// GitHub opens a repo as the iamhero GitHub App. The tenant is explicit: the
// installation must be bound to it, and an activity has no session.
type GitHub interface {
	Open(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (Repo, error)
}

// Repo is one repo seen through a short-lived installation token.
type Repo interface {
	PullRequest(ctx context.Context, number int) (PRState, error)
	// PullState is PullRequest without the files.
	PullState(ctx context.Context, number int) (PRState, error)
	// Rules is what the default branch of the repo says about pull requests, never
	// the branch of one. A file that cannot be used is prpolicy.ErrUnusable.
	Rules(ctx context.Context) (prpolicy.Policy, error)
	// CheckRuns returns the latest check runs of the commit and how many
	// GitHub has in all.
	CheckRuns(ctx context.Context, sha string) (checks []Check, total int, err error)
	// Label puts a label on the pull request, one that is there already changes
	// nothing. Unlabel takes it off, also when it is not there. ErrLabelRefused: GitHub
	// does not let the App do it. ErrLabelNotAsked: nothing was changed, for now.
	Label(ctx context.Context, number int, label string) error
	Unlabel(ctx context.Context, number int, label string) error
	// JobLog is the log of a job of GitHub Actions, whose id is that of its check run; the
	// caller closes it. ErrNoLog, ErrLogMissing: there is none.
	JobLog(ctx context.Context, job int64) (io.ReadCloser, error)
	// Says is what a check run says of itself, any step of its job can write that.
	Says(ctx context.Context, run int64) (runsays.Said, error)
	// WorkflowRuns are the runs of GitHub Actions on a commit, those of every workflow and
	// event. ErrNoLog: the App may not read them.
	WorkflowRuns(ctx context.Context, sha string) ([]WorkflowRun, error)
	// Workflows are all workflow files on the default branch, by their path.
	Workflows(ctx context.Context) (map[string][]byte, error)
	// WorkflowFile is a workflow file, by the path that its run names, as it is at the
	// commit sha; nil when there is none.
	WorkflowFile(ctx context.Context, path, sha string) ([]byte, error)
	// RerunJob runs a job once more; one that was run again already is left alone.
	// After ErrRerunNotAsked and ErrRerunRefused nothing was started, after any other error
	// nobody knows.
	RerunJob(ctx context.Context, job int64) error
	// Commits are the commits of the PR's branch that its base does not have,
	// the oldest first, at most MaxPRCommits.
	Commits(ctx context.Context, number int) ([]Commit, error)
	// Merge squash-merges the PR; sha is the head the gate judged. It returns
	// the sha of the commit on the base branch.
	Merge(ctx context.Context, number int, sha string, msg Message) (string, error)
}

// WorkflowRun is one run of a workflow. GitHub counts the ids up.
type WorkflowRun struct {
	ID       int64  `json:"id"`
	Workflow int64  `json:"workflow_id"`
	Path     string `json:"path"` // of the workflow file in the repo
	// CreatedAt is when its event came; a second attempt does not change it.
	CreatedAt time.Time `json:"created_at"`
	// Suite is the check suite of its jobs, also when they run again: then Attempt goes up.
	Suite      int64  `json:"check_suite_id"`
	Attempt    int    `json:"run_attempt"`
	Event      string `json:"event"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	// PullRequests are the open ones that the run is for, by their number.
	PullRequests []PRNumber `json:"pull_requests"`
}

// PRNumber is a pull request that a run is for.
type PRNumber struct {
	Number int `json:"number"`
}

// Commit is one commit of a pull request.
type Commit struct {
	Message string
	// Merge: it has more than one parent.
	Merge bool
}

// Message is the text of a squash commit.
type Message struct{ Title, Body string }

// MaxPRCommits is how many commits of a PR GitHub lists.
const MaxPRCommits = 250

// Tasks is the task side: read, comment, move. Comments and moves are made
// by the system actor, so the task timeline says "auto-merge" did them.
type Tasks interface {
	Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	Comment(ctx context.Context, id bson.ObjectID, body string) error
	// Blocker is a comment of the type that says what keeps the task from going on.
	Blocker(ctx context.Context, id bson.ObjectID, body string) error
	// MoveStatus moves nothing, and says so, when somebody moved the task since
	// it was read as seen.
	MoveStatus(ctx context.Context, seen *taskmodel.Task, to string) (moved bool, err error)
	// MoveFor is MoveStatus for the verdict of the key: the step in the history of the task
	// names it. It asks still right before each try of the write.
	MoveFor(ctx context.Context, seen *taskmodel.Task, to, key string, still func(context.Context) (bool, error)) (moved bool, err error)
	// MoveForConflict is MoveFor to in progress that the hand-out counts as a back.
	MoveForConflict(ctx context.Context, seen *taskmodel.Task, key string, still func(context.Context) (bool, error)) (moved bool, err error)
}

// Said is the lock that keeps a comment to once per key across concurrent
// runs: Reserve is atomic (false = somebody holds the key), Release gives
// back only what this run reserved, after its comment failed.
type Said interface {
	Reserve(ctx context.Context, taskID bson.ObjectID, key string) (bool, error)
	Release(ctx context.Context, taskID bson.ObjectID, key string) error
}

// Settings is the project side.
type Settings interface {
	// Enabled is the project's "auto-merge agent PRs" setting.
	Enabled(ctx context.Context, projectID bson.ObjectID) (bool, error)
	// Repos are the project's repos, lowercase owner/name.
	Repos(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	// RequiredChecks are the check names the project requires on a PR head
	// (HERO-263); empty = none beyond "every check that ran passed".
	RequiredChecks(ctx context.Context, projectID bson.ObjectID) ([]string, error)
}

// Runs lists the PRs that runs of a task recorded.
type Runs interface {
	PRs(ctx context.Context, taskID bson.ObjectID) ([]RunPR, error)
}

// Reviews says whether the reviews of a head let it be merged (HeadGate). With
// none wired nothing is merged.
type Reviews interface {
	// codexOnly: the ok has to be of a Codex session or a person.
	MergeHold(ctx context.Context, t *taskmodel.Task, repo, sha string, codexOnly bool) (reaction.Hold, error)
	// Version changes with every verdict of the task and every asked review that
	// starts or ends. It reads the store only.
	Version(ctx context.Context, taskID bson.ObjectID) (string, error)
	// Approved: an ok that counts stands on the head, and no back came after it.
	Approved(ctx context.Context, t *taskmodel.Task, repo, sha string) (bool, error)
	// Weigh marks an ok on the head that MergeHold would leave out, for a head that
	// is not to be merged yet: another reviewer can be asked meanwhile.
	Weigh(ctx context.Context, t *taskmodel.Task, repo, sha string) error
}

// Tiers is the tier gate (HERO-511). It is optional: with none wired, or with
// the project's "tier gates" switch off, auto-merge is judged exactly as before.
type Tiers interface {
	// GatesOn: the project's switch is on and the task has a tier (a repo).
	GatesOn(ctx context.Context, t *taskmodel.Task) (bool, error)
	// JudgeMerge records the actual tier of the diff read for this head and
	// says whether the tier holds the merge.
	JudgeMerge(ctx context.Context, t *taskmodel.Task, d tasktier.Diff) (tasktier.Verdict, error)
}
