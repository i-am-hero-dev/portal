package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ProdChecksOut is run_prod_checks' reply: the counts and the task, whose
// scenarios carry the machine checks (HERO-145).
type ProdChecksOut struct {
	Passed int     `json:"passed"`
	Failed int     `json:"failed"`
	Task   TaskOut `json:"task"`
}

// MachineCheckView is the check iamhero ran on a @prod scenario.
type MachineCheckView struct {
	Pass    bool   `json:"pass"`
	Status  int    `json:"status"`
	Excerpt string `json:"excerpt,omitempty"`
	Reason  string `json:"reason,omitempty"`
	At      string `json:"at"`
}

func machineCheckView(c *taskmodel.ProdCheck) *MachineCheckView {
	if c == nil {
		return nil
	}
	return &MachineCheckView{Pass: c.Pass, Status: c.Status, Excerpt: c.Excerpt, Reason: c.Reason, At: c.At.UTC().Format("2006-01-02T15:04:05Z")}
}

// CICheckView is the GitHub check run of a @ci scenario: written only by the
// GitHub webhook, never by an agent.
type CICheckView struct {
	Name       string `json:"name"`
	Pass       bool   `json:"pass"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"url,omitempty"`
	SHA        string `json:"sha"`
	At         string `json:"at"`
}

func ciCheckView(c *taskmodel.CICheck) *CICheckView {
	if c == nil {
		return nil
	}
	return &CICheckView{Name: c.Name, Pass: c.Pass, Conclusion: c.Conclusion, URL: c.URL, SHA: c.SHA, At: c.At.UTC().Format("2006-01-02T15:04:05Z")}
}

func (s *Server) addProdCheckTool() {
	addTool(s.mcp, &mcp.Tool{
		Name:        "run_prod_checks",
		Description: "Have iamhero run the task's @prod scenario checks itself now (GET the URL, compare status and body) and wait for the result. They also run when the task moves to review. The result is machine evidence on each scenario (machine_check in get_task); you cannot write it.",
	}, s.runProdChecks)
}

func (s *Server) runProdChecks(ctx context.Context, _ *mcp.CallToolRequest, in TaskKeyIn) (*mcp.CallToolResult, ProdChecksOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ProdChecksOut{}, err
	}
	pc, ok := s.cfg.Tasks.(task.ProdChecker)
	if !ok {
		return nil, ProdChecksOut{}, errx.Validation("prod checks are not available on this server")
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, ProdChecksOut{}, err
	}
	passed, failed, err := pc.RunProdChecks(ctx, t.ID.Hex())
	if err != nil {
		return nil, ProdChecksOut{}, fmt.Errorf("run prod checks of %s: %w", t.Key, err)
	}
	_, out, err := s.taskOut(ctx, t.Key)
	if err != nil {
		return nil, ProdChecksOut{}, err
	}
	return nil, ProdChecksOut{Passed: passed, Failed: failed, Task: out}, nil
}
