package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/pkg/errx"
)

// checked is the task service that can also run @prod checks.
type checked struct {
	*taskMocks
	*taskmocks.ProdChecker
}

func TestMCP_RunProdChecks(t *testing.T) {
	r := newRig(t)
	checks := taskmocks.NewProdChecker(t)
	r.cfg.Tasks = checked{r.tasks, checks}
	r.serve()
	args := map[string]any{"task_key": "WORK-1"}
	checks.EXPECT().RunProdChecks(mock.Anything, r.work.ID.Hex()).Return("run-1", nil).Once()
	out := r.must("run_prod_checks", args)
	assert.Contains(t, out, `"run_id":"run-1"`)
	assert.Contains(t, out, `"status":"queued"`)
	checks.EXPECT().RunProdChecks(mock.Anything, r.work.ID.Hex()).Return("", errx.Validation("this task has no @prod scenario to check")).Once()
	assert.Contains(t, r.refused("run_prod_checks", args), "no @prod scenario")
}
