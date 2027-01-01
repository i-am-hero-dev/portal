package mcpserver

import (
	"cmp"
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Releases answers which commit of a project may ship.
type Releases interface {
	Candidate(ctx context.Context, projectID bson.ObjectID) (*release.State, error)
	// Hold keeps a commit off production; Approve lets a commit
	// ship without an ok verdict; Clear ends either.
	Hold(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*releasemodel.Mark, error)
	Clear(ctx context.Context, projectID bson.ObjectID, markID string) (*releasemodel.Mark, error)
	// ClearOfAgent is Clear that refuses what a person set.
	ClearOfAgent(ctx context.Context, projectID bson.ObjectID, markID string) (*releasemodel.Mark, error)
	Approve(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*releasemodel.Mark, error)
	// ApproveOfAgent is Approve that refuses once a person withdrew an approval of the commit.
	ApproveOfAgent(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*releasemodel.Mark, error)
	// SetChecksFrom says which checks a commit must have passed and where; none = no
	// candidate, from "" = as it is set.
	SetChecksFrom(ctx context.Context, projectID bson.ObjectID, names []string, from string) ([]string, error)
	// Status says where a commit is on its way to production; "" = what runs there.
	Status(ctx context.Context, projectID bson.ObjectID, sha string) (*release.CommitStatus, error)
	// OpenPulls lists the open pull requests of a project, PullsOf those of a
	// task's record, each with why it waits.
	OpenPulls(ctx context.Context, projectID bson.ObjectID) ([]release.Pull, error)
	PullsOf(ctx context.Context, rec *deliverymodel.Delivery) ([]release.Pull, error)
	// MayClose refuses to close a task against the closing rule.
	MayClose(ctx context.Context, t *taskmodel.Task) error
}

// ReleaseProjectIn names a project.
type ReleaseProjectIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
}

// ReleaseChecksIn is the set_release_checks input.
type ReleaseChecksIn struct {
	ProjectKey string   `json:"project_key" jsonschema:"project key such as HERO"`
	Checks     []string `json:"checks" jsonschema:"check run names that must have succeeded at a commit of the default branch, e.g. [\"tests\"]; replaces the list"`
	From       string   `json:"from,omitempty" jsonschema:"where they must have succeeded: main (at the commit itself) or pull_request (at the last commit of the merged pull request that made it; a commit pushed straight to the branch still needs its own); omit to keep"`
}

// ReleaseChecksOut is the list now in force.
type ReleaseChecksOut struct {
	Checks []string `json:"checks"`
}

// ReleaseCommit is a commit in a release answer.
type ReleaseCommit struct {
	SHA   string `json:"sha"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

// ReleaseSkipped is a commit of which the deploy ships nothing.
type ReleaseSkipped struct {
	ReleaseCommit
	Only string `json:"only"` // the parts of the product it changes, such as runner
}

// ReleaseBlock is what stands in the way.
type ReleaseBlock struct {
	Reason string         `json:"reason"` // hold, review_back, no_task, not_reviewed, checks, production
	Detail string         `json:"detail"`
	Commit *ReleaseCommit `json:"commit,omitempty"`
	Tasks  []string       `json:"tasks,omitempty"`
}

// ReleasePassedOver says why a green commit is not the candidate.
type ReleasePassedOver struct {
	Commit *ReleaseCommit `json:"commit"`
	Detail string         `json:"detail"`
	// HeldBy is the commit in it that keeps it back, AcceptedAt the later commit
	// where the ok was given.
	HeldBy     *ReleaseBlock  `json:"held_by"`
	AcceptedAt *ReleaseCommit `json:"accepted_at"`
}

// ReleaseOut is the release_candidate answer.
type ReleaseOut struct {
	// Candidate is absent when nothing may ship.
	Candidate *ReleaseCommit `json:"candidate,omitempty"`
	UpToDate  bool           `json:"up_to_date,omitempty"`
	// EarlierMayShip is never left out: a deploy tells an empty list from a hub without it.
	EarlierMayShip []string `json:"earlier_may_ship"`
	// Blocked is the first commit that holds the rest, Checks the newest one
	// that only waits for its checks.
	Blocked *ReleaseBlock `json:"blocked,omitempty"`
	Checks  *ReleaseBlock `json:"waits_for_checks,omitempty"`
	// PassedOver is a green commit newer than Candidate, and older than Blocked if
	// there is one, that may not ship.
	PassedOver *ReleasePassedOver `json:"passed_over,omitempty"`

	// TextOnly are the commits after production that change only texts: they need
	// no task and no review.
	TextOnly []*ReleaseCommit `json:"text_only,omitempty"`

	// NotInDeploy are those with code that the deploy does not ship, by the repo's
	// own list: they hold nothing here.
	NotInDeploy []*ReleaseSkipped `json:"not_in_deploy,omitempty"`

	// Marks are the open holds and the approvals of the commits after production.
	Marks []ReleaseMark `json:"marks,omitempty"`

	Repo       string   `json:"repo,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	Production string   `json:"production,omitempty"`
	Head       string   `json:"head,omitempty"`
	Commits    int      `json:"commits_after_production"`
	Required   []string `json:"required_checks,omitempty"`
	// From is where they must have succeeded: main or pull_request.
	From string `json:"required_checks_from,omitempty"`

	ReadAt  string `json:"read_at,omitempty"`
	Problem string `json:"read_problem,omitempty"`
	// CardURL is the Release card, where the owner sees and changes all this.
	CardURL string `json:"card_url,omitempty"`
}

// WithReleases turns on the release tools.
func (s *Server) WithReleases(r Releases) *Server {
	s.releases = r
	addTool(s.mcp, &mcp.Tool{
		Name: "release_candidate", Annotations: readOnly,
		Description: "Which commit of a project's default branch may ship now: the newest one that passed the required checks and whose commits since production all have an ok review of their own; a commit that changes only texts (text_only) or nothing the deploy ships (not_in_deploy) needs none. " +
			"Also earlier_may_ship: the commits before the candidate that may still ship, the first commit that holds the rest, with the reason, and passed_over: a newer green commit that may not ship, and why. No candidate = deploy nothing. Example: {\"project_key\":\"HERO\"}. See guide topic release.",
	}, s.releaseCandidate)
	addTool(s.mcp, &mcp.Tool{
		Name:        "set_release_checks",
		Description: "Set which checks must have succeeded before a commit of the default branch may ship, and with from where: main or pull_request. Only a browser session or a token with releases:write may. Example: {\"project_key\":\"HERO\",\"checks\":[\"tests\"]}.",
	}, s.setReleaseChecks)
	addTool(s.mcp, &mcp.Tool{Name: "list_open_prs", Description: "The open pull requests of a project that belong to a task, each with its head, finished checks, review, hold and waits: why it is not merged. From what iamhero has stored; a pull request without a task key is not known. Example: {\"project_key\":\"HERO\"}.", Annotations: readOnly}, s.listOpenPRs)
	s.registerReleaseMarkTools()
	s.registerReleaseStatus()
	return s
}

func (s *Server) releaseCandidate(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseProjectIn) (*mcp.CallToolResult, ReleaseOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ReleaseOut{}, err
	}
	id, err := s.releaseProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReleaseOut{}, err
	}
	st, err := s.releases.Candidate(ctx, id)
	if err != nil {
		return nil, ReleaseOut{}, err
	}
	out := releaseOut(st)
	if st.Line != nil {
		out.CardURL = s.releaseCardURL(id)
	}
	return nil, out, nil
}

func (s *Server) setReleaseChecks(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseChecksIn) (*mcp.CallToolResult, ReleaseChecksOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ReleaseChecksOut{}, err
	}
	if err := requireReleaseToken(ctx, "set the release checks"); err != nil {
		return nil, ReleaseChecksOut{}, err
	}
	id, err := s.releaseProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReleaseChecksOut{}, err
	}
	names, err := s.releases.SetChecksFrom(ctx, id, in.Checks, in.From)
	return nil, ReleaseChecksOut{Checks: names}, err
}

func (s *Server) releaseProject(ctx context.Context, key string) (bson.ObjectID, error) {
	id, _, err := s.projectIDByKey(ctx, key)
	if err != nil {
		return bson.NilObjectID, err
	}
	return bson.ObjectIDFromHex(id)
}

// releaseCardURL is the link that opens the project page at its Release card.
func (s *Server) releaseCardURL(projectID bson.ObjectID) string {
	return s.cfg.BaseURL + "/projects/" + projectID.Hex() + "#release"
}

func releaseOut(st *release.State) ReleaseOut {
	l, a := st.Line, &st.Answer
	out := ReleaseOut{UpToDate: a.UpToDate, Candidate: releaseCommit(a.Candidate), Blocked: releaseBlock(a.Blocked), Checks: releaseBlock(a.Checks), EarlierMayShip: []string{}}
	for _, c := range a.Earlier {
		out.EarlierMayShip = append(out.EarlierMayShip, c.SHA)
	}
	if p := a.PassedOver; p != nil {
		out.PassedOver = &ReleasePassedOver{Commit: releaseCommit(p.Commit), Detail: p.Detail, HeldBy: releaseBlock(p.By), AcceptedAt: releaseCommit(p.AcceptedAt)}
	}
	if l == nil {
		return out
	}
	for i := range l.Commits {
		if l.Commits[i].TextOnly {
			out.TextOnly = append(out.TextOnly, releaseCommit(&l.Commits[i]))
		}
		if part := l.Commits[i].NotInDeploy; part != "" {
			out.NotInDeploy = append(out.NotInDeploy, &ReleaseSkipped{ReleaseCommit: *releaseCommit(&l.Commits[i]), Only: part})
		}
	}
	for i := range st.Marks {
		m := releaseMark(&st.Marks[i])
		if counts, why, known := st.ApprovalCounts(&st.Marks[i]); known {
			m.Counts, m.Note = &counts, why
		}
		out.Marks = append(out.Marks, m)
	}
	out.Repo, out.Branch, out.Production, out.Head = l.Repo, l.Branch, l.Production, l.Head
	out.Commits, out.Required, out.Problem = l.Total, l.Checks, l.Problem
	if len(l.Checks) > 0 {
		out.From = cmp.Or(l.ChecksFrom, releasemodel.ChecksFromMain)
	}
	if !l.ReadAt.IsZero() {
		out.ReadAt = l.ReadAt.UTC().Format(time.RFC3339)
	}
	return out
}

func releaseCommit(c *releasemodel.Commit) *ReleaseCommit {
	if c == nil {
		return nil
	}
	return &ReleaseCommit{SHA: c.SHA, Title: c.Title, URL: c.URL}
}

func releaseBlock(b *release.Block) *ReleaseBlock {
	if b == nil {
		return nil
	}
	return &ReleaseBlock{Reason: string(b.Reason), Detail: b.Detail, Commit: releaseCommit(b.Commit), Tasks: b.Tasks}
}
