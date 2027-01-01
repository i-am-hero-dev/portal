package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskpr"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// PullRequests opens the pull requests of tasks and finds them at the hand-over.
type PullRequests interface {
	Open(ctx context.Context, t *taskmodel.Task, repo string) (taskpr.Opened, error)
	CheckHandOver(ctx context.Context, t *taskmodel.Task, r *taskmodel.Report) error
	// HeadsNow reads the last commits of the task's open pull requests from GitHub.
	HeadsNow(ctx context.Context, t *taskmodel.Task) (taskmodel.PullHeads, error)
	// Used reports whether the project works through pull requests.
	Used(ctx context.Context, projectID bson.ObjectID) (bool, error)
}

// OpenPRIn is the open_pr input.
type OpenPRIn struct {
	TaskKey   string `json:"task_key" jsonschema:"task key such as HERO-12; you must hold its claim"`
	Repo      string `json:"repo" jsonschema:"a repo of the task's project as owner/name"`
	SessionID string `json:"session_id,omitempty" jsonschema:"your own session id, the one you gave claim_task"`
}

// OpenedPROut is the pull request of a task.
type OpenedPROut struct {
	TaskKey string `json:"task_key"`
	Repo    string `json:"repo"`
	Number  int    `json:"number"`
	URL     string `json:"url"`
	HeadSHA string `json:"head_sha" jsonschema:"the last commit that GitHub has on the branch"`
	Base    string `json:"base"`
	Existed bool   `json:"existed,omitempty" jsonschema:"it was open already"`
}

// WithPullRequests offers open_pr and has a hand-over look for its pull request.
func (s *Server) WithPullRequests(p PullRequests) {
	s.pulls = p
	addTool(s.mcp, &mcp.Tool{
		Name: "open_pr",
		Description: "Open the pull request of a task you hold, from the branch hero/<TASK-KEY> into the repo's default branch. Push the branch yourself first. " +
			"iamhero opens it as its GitHub App and records it: only such a pull request can be merged by itself, after the ok of a review and green checks and where the merge policy (owner_merges in .iamhero/pull-requests.yaml, the project's auto-merge, the tier) leaves it to iamhero. " +
			"Calling it again returns the same one. One that was opened by hand is not taken over. " +
			"Example: {\"task_key\":\"HERO-12\",\"repo\":\"alice/portal\"}.",
	}, s.openPR)
}

func (s *Server) openPR(ctx context.Context, _ *mcp.CallToolRequest, in OpenPRIn) (*mcp.CallToolResult, OpenedPROut, error) {
	if err := refuseRunToken(ctx, "open_pr"); err != nil {
		return nil, OpenedPROut{}, err
	}
	if err := requireScope(ctx, model.ScopeTasksWork); err != nil {
		return nil, OpenedPROut{}, err
	}
	sid, known, err := s.ownSession(ctx, in.SessionID)
	if err != nil {
		return nil, OpenedPROut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, OpenedPROut{}, err
	}
	if err = s.refuseOtherSession(ctx, sid, "No pull request was opened."); err != nil {
		return nil, OpenedPROut{}, err
	}
	if known {
		ctx = asSession(ctx, sid)
	}
	if who := actor.FromContext(ctx, "").ID; !t.Claim.ActiveAt(utc.Now()) || !actor.MayHold(who, t.Claim.ActorID) {
		return nil, OpenedPROut{}, errx.Conflict("you do not hold " + t.Key + ": claim_task first, open_pr is for the session that works on the task")
	}
	pr, err := s.pulls.Open(ctx, t, in.Repo)
	if err != nil {
		return nil, OpenedPROut{}, err
	}
	return nil, OpenedPROut{TaskKey: t.Key, Repo: in.Repo, Number: pr.Number, URL: pr.URL, HeadSHA: pr.HeadSHA, Base: pr.Base, Existed: pr.Existed}, nil
}
