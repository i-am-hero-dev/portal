package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
)

// MarkCommitIn is the hold_commit and approve_commit input.
type MarkCommitIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	SHA        string `json:"sha" jsonschema:"a commit after production, 7 characters or more"`
	Reason     string `json:"reason" jsonschema:"why, one line up to 300 characters; the owner reads it"`
}

// HoldIn is the hold_commit input: a commit, or an open pull request.
type HoldIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	SHA        string `json:"sha,omitempty" jsonschema:"a commit after production, 7 characters or more"`
	PR         int    `json:"pr,omitempty" jsonschema:"instead of sha: the number of an open pull request that iamhero must not merge"`
	Repo       string `json:"repo,omitempty" jsonschema:"owner/name of the pull request; needed only when several repos of the project have one with this number"`
	Reason     string `json:"reason" jsonschema:"why, one line up to 300 characters; the owner reads it"`
}

// ClearMarkIn is the clear_mark input.
type ClearMarkIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	MarkID     string `json:"mark_id" jsonschema:"the id from hold_commit, approve_commit or marks of release_candidate; of a hold on a pull request, from list_open_prs or get_delivery"`
}

// ReleaseMark is a hold or an approval.
type ReleaseMark struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // hold or approval
	SHA    string `json:"sha,omitempty"`
	PR     int    `json:"pr,omitempty"` // a hold on a pull request; sha is its head
	Repo   string `json:"repo,omitempty"`
	Reason string `json:"reason"`
	By     string `json:"by"`
	At     string `json:"at"`
	// Counts and Note are set in release_candidate on each approval: whether it lets its
	// commit ship, and why.
	Counts    *bool  `json:"counts,omitempty"`
	Note      string `json:"note,omitempty"`
	ClearedBy string `json:"cleared_by,omitempty"`
	ClearedAt string `json:"cleared_at,omitempty"`
}

// ReleaseMarkOut wraps one mark.
type ReleaseMarkOut struct {
	Mark ReleaseMark `json:"mark"`
}

func (s *Server) registerReleaseMarkTools() {
	addTool(s.mcp, &mcp.Tool{
		Name: "hold_commit",
		Description: "Keep a commit of the default branch, and all after it, off production, with the reason. With pr instead of sha: keep iamhero from merging an open pull request, whatever is pushed to it (a person can still merge it on GitHub). Any agent may; only a browser session or a token with releases:write clears it, and an orchestrator run when an agent set it. " +
			"Example: {\"project_key\":\"HERO\",\"sha\":\"a1b2c3d4\",\"reason\":\"first count the rows on production\"}.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in HoldIn) (*mcp.CallToolResult, ReleaseMarkOut, error) {
		if in.PR != 0 || in.SHA == "" {
			return s.holdPR(ctx, &in)
		}
		return s.markCommit(ctx, in.ProjectKey, "", func(id bson.ObjectID) (*releasemodel.Mark, error) {
			return s.releases.Hold(ctx, id, in.SHA, in.Reason)
		})
	})
	addTool(s.mcp, &mcp.Tool{
		Name:        "clear_mark",
		Description: "End a hold on a commit or a pull request, or withdraw an approval. Only a browser session or a token with releases:write may, and an orchestrator run for what an agent set; the record keeps who set and who cleared it. Example: {\"project_key\":\"HERO\",\"mark_id\":\"<id>\"}.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ClearMarkIn) (*mcp.CallToolResult, ReleaseMarkOut, error) {
		return s.clearMark(ctx, &in)
	})
	addTool(s.mcp, &mcp.Tool{
		Name: "approve_commit",
		Description: "Let a commit ship without an ok review: its scenario can only be checked on production. For a commit that names no task get an ok of a Codex session instead. Only a browser session or a token with releases:write may, and an orchestrator run unless a person withdrew an approval of this commit. It does not accept the task. A later back cancels the approval of an orchestrator run, not that of a person. " +
			"Example: {\"project_key\":\"HERO\",\"sha\":\"a1b2c3d4\",\"reason\":\"S3 can only be checked on production\"}.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in MarkCommitIn) (*mcp.CallToolResult, ReleaseMarkOut, error) {
		return s.markCommit(ctx, in.ProjectKey, "approve a commit", func(id bson.ObjectID) (*releasemodel.Mark, error) {
			if isOrchestrator(ctx) {
				return s.releases.ApproveOfAgent(ctx, id, in.SHA, in.Reason)
			}
			return s.releases.Approve(ctx, id, in.SHA, in.Reason)
		})
	})
}

// requireReleaseToken lets through a browser session and a token the owner gave
// the releases:write scope. A computer's token never has it, whichever of the
// agents there asks.
func requireReleaseToken(ctx context.Context, what string) error {
	if err := requireOwnerTokenFor(ctx, what); err != nil {
		return err
	}
	if !tokenhandlers.HasScope(ctx, model.ScopeReleasesWrite) {
		return errx.Forbidden("this token cannot " + what + ": it lacks the releases:write scope. A missing ok is cleared by a review, for a commit without a task by one of a Codex session (guide topic release). The owner can do both on the task page and on the Release card (card_url of release_candidate)")
	}
	return nil
}

// requireMarkRight is requireReleaseToken that also lets an orchestrator run
// through: ending a hold and approving a commit are its work. The run gate keeps
// it to its project, a mark that a person set stays (ClearOfAgent), an approval that a person
// withdrew stays withdrawn (ApproveOfAgent), and the
// required checks stay the owner's.
func requireMarkRight(ctx context.Context, what string) error {
	if isOrchestrator(ctx) && tokenhandlers.HasScope(ctx, model.ScopeReleasesWrite) {
		return nil
	}
	return requireReleaseToken(ctx, what)
}

// markCommit checks the token and does one change; ownerAction names what only
// a token with releases:write may do, "" = every writer.
func (s *Server) markCommit(ctx context.Context, projectKey, ownerAction string, do func(bson.ObjectID) (*releasemodel.Mark, error)) (*mcp.CallToolResult, ReleaseMarkOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	if ownerAction != "" {
		if err := requireMarkRight(ctx, ownerAction); err != nil {
			return nil, ReleaseMarkOut{}, err
		}
	}
	id, err := s.releaseProject(ctx, projectKey)
	if err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	m, err := do(id)
	if err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	return nil, ReleaseMarkOut{Mark: releaseMark(m)}, nil
}

func releaseMark(m *releasemodel.Mark) ReleaseMark {
	out := ReleaseMark{ID: m.ID.Hex(), Kind: m.Kind, SHA: m.SHA, Reason: m.Reason, By: m.ByName, At: m.At.UTC().Format(time.RFC3339)}
	if out.By == "" {
		out.By = m.ByID
	}
	if m.ClearedAt != nil {
		out.ClearedAt, out.ClearedBy = m.ClearedAt.UTC().Format(time.RFC3339), m.ClearedByName
		if out.ClearedBy == "" {
			out.ClearedBy = m.ClearedByID
		}
	}
	return out
}
