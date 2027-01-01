package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const toolRebuild = "rebuild_pr"

// RebuildPRIn is the rebuild_pr input.
type RebuildPRIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
	SHA     string `json:"sha" jsonschema:"full sha of the head of the task's open pull request; it needs an ok"`
}

// RebuildPROut says what the build was asked for.
type RebuildPROut struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	SHA    string `json:"sha"`
}

// WithRebuild offers rebuild_pr, the project manager's form of the button on the task page.
func (s *Server) WithRebuild(pulls release.TaskPulls, records release.BuildRecords) {
	addTool(s.mcp, &mcp.Tool{
		Name: toolRebuild,
		Description: "Ask for one more build of the head of a task's open pull request, for a key of the role Project manager only. " +
			"The head needs an ok and its newest build ended red or cancelled, none queued or running; at most 2 by hand per head, shared with the button of the task page. " +
			"The build starts later: the task's history says the new run, or why it was refused; no line within 10 minutes = it was not started. Example: {\"task_key\":\"HERO-12\",\"sha\":\"<40 hex>\"}.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in RebuildPRIn) (*mcp.CallToolResult, RebuildPROut, error) {
		out, err := s.rebuildPR(ctx, pulls, records, in)
		return nil, out, err
	})
}

func (s *Server) rebuildPR(ctx context.Context, pulls release.TaskPulls, records release.BuildRecords, in RebuildPRIn) (RebuildPROut, error) {
	var none RebuildPROut
	if err := requireOwnerTokenFor(ctx, "ask for a build"); err != nil {
		return none, err
	}
	// The role and nothing else: the owner has the button, and a key without a role is not them.
	tok := tokenhandlers.TokenFromContext(ctx)
	if tok == nil || tok.Role != tokenmodel.KeyProjectManager {
		return none, errx.Forbidden("only a key of the role Project manager may ask for a build")
	}
	if err := requireScope(ctx, tokenmodel.ScopeReleasesWrite); err != nil {
		return none, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return none, err
	}
	// A key may say it is "user": the record must still name the key and not the owner.
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	// Other members of a shared tenant read the history: the team's name of the key, and its id.
	ctx = actor.Set(ctx, actor.Actor{ID: who.ID, Type: actor.TypeAgent, Name: tok.NameForTeam() + " · key " + tok.KeyID()})
	// Only the task of the branch: the merge reads the ok of that task and of no other.
	pr, err := release.AskBuild(ctx, pulls, records, t.ID, t.ProjectID, in.SHA, "no open pull request from the branch of "+t.Key+" has this head",
		func(p release.Pull) bool { return p.HeadSHA == in.SHA && p.OfTask(t.Key) })
	if err != nil {
		return none, err
	}
	return RebuildPROut{Repo: pr.Repo, Number: pr.Number, SHA: in.SHA}, nil
}
