package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/release"
)

// OpenPRView is where an open pull request stands. Waits says why it is not merged.
type OpenPRView struct {
	Waits     string          `json:"waits,omitempty"`
	Review    string          `json:"review,omitempty"` // of the head: ok, back or none
	Checks    []PRCheckView   `json:"checks,omitempty"`
	Hold      *ReleaseMark    `json:"hold,omitempty"`
	AutoMerge *PRAutoMergeOut `json:"auto_merge,omitempty"`
}

// PRCheckView is a finished check of the head.
type PRCheckView struct {
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"url,omitempty"`
}

// PRAutoMergeOut is how iamhero last judged the head.
type PRAutoMergeOut struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
	At      string `json:"at"`
}

// OpenPR is one line of list_open_prs.
type OpenPR struct {
	TaskKey string `json:"task_key"`
	PRView
	Title  string `json:"title,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// OpenPRsOut is the list_open_prs answer.
type OpenPRsOut struct {
	PRs []OpenPR `json:"prs"`
}

func (s *Server) listOpenPRs(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseProjectIn) (*mcp.CallToolResult, OpenPRsOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, OpenPRsOut{}, err
	}
	id, err := s.releaseProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, OpenPRsOut{}, err
	}
	pulls, err := s.releases.OpenPulls(ctx, id)
	if err != nil {
		return nil, OpenPRsOut{}, err
	}
	out := OpenPRsOut{PRs: make([]OpenPR, 0, len(pulls))}
	for i := range pulls {
		p := &pulls[i]
		out.PRs = append(out.PRs, OpenPR{
			TaskKey: p.TaskKey, Title: p.Title, Branch: p.Branch,
			PRView: PRView{Repo: p.Repo, Number: p.Number, State: p.State, URL: p.URL, Head: p.HeadSHA, OpenPRView: openPRView(p)},
		})
	}
	return nil, out, nil
}

func openPRView(p *release.Pull) *OpenPRView {
	v := &OpenPRView{Waits: p.Waits, Review: p.Reviewed}
	if v.Review == "" {
		v.Review = "none"
	}
	for _, c := range p.Checks {
		v.Checks = append(v.Checks, PRCheckView{Name: c.Name, Conclusion: c.Conclusion, URL: c.URL})
	}
	if h := p.Hold(); h != nil {
		m := pullMark(p.PR, h)
		v.Hold = &m
	}
	if m := p.Merge; m != nil {
		v.AutoMerge = &PRAutoMergeOut{Outcome: m.Outcome, Reason: m.Reason, At: m.At.UTC().Format(time.RFC3339)}
	}
	return v
}
