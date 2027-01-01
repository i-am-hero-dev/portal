package activities

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/promptfence"
	"iamhero.dev/pkg/promptfence/fencetest"
)

// hostileContext puts payload into every field of the context that someone
// else wrote.
func hostileContext(p string) *model.PlanningContext {
	return &model.PlanningContext{
		Task:          model.TaskSummary{Priority: "high"},
		CodeSymbols:   []model.CodeSymbolRef{{SymbolName: "f" + p, SymbolType: "fn" + p, FilePath: "a/" + p, Language: "go" + p}},
		ExistingTasks: []model.TaskSummary{{Key: "A-1" + p, Title: "t" + p, Status: "todo" + p}},
		ProjectMeta:   model.ProjectMetaSummary{Name: "n" + p, Description: "d\n" + p, SymbolCount: 3, Languages: []string{"go" + p}},
	}
}

// No closing- or opening-marker variant of either fence, in any untrusted
// field of the planning prompt (task text, symbols, other tasks, project),
// adds a marker to the prompt.
func TestBuildUserPrompt_NoFieldClosesOrOpensABlock(t *testing.T) {
	for _, f := range []promptfence.Fence{taskFence, contextFence} {
		for _, c := range fencetest.Hostile(f) {
			p := buildUserPrompt("t "+c, "d "+c, hostileContext(c))
			fencetest.Sealed(t, taskFence, p, c)
			fencetest.Sealed(t, contextFence, p, c)
		}
	}
}

// A context bigger than the budget is cut before its block is closed.
func TestBuildUserPrompt_OversizedContextKeepsItsClosingMarker(t *testing.T) {
	ctx := hostileContext("")
	for i := 0; i < 5000; i++ {
		ctx.ExistingTasks = append(ctx.ExistingTasks, model.TaskSummary{Key: "A-1", Title: strings.Repeat("x", 80), Status: "todo"})
	}
	p := buildUserPrompt("t", strings.Repeat("d", maxContextChars), ctx)
	assert.LessOrEqual(t, len(p), maxContextChars)
	fencetest.Sealed(t, taskFence, p, "oversized")
	fencetest.Sealed(t, contextFence, p, "oversized")
}
