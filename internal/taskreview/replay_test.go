package taskreview

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

// replayCase is one sample agent task with the verdict a PRD review should
// reach and the model's canned answer for it. The answers stand in for the
// model, so this test proves the pipeline end to end (prompt, parse, verdict,
// status, comment) and that nothing but todo tasks is moved; whether the real
// model reaches the same verdicts is checked by running it with the switch on.
type replayCase struct {
	key, title, prdWord, answer string
	wantState, wantStatus       string
}

// TestReplay_SampleAgentTasks plays five sample agent tasks: the one that
// serves the PRD goes through, the four that do not are parked or cancelled
// with a reason.
func TestReplay_SampleAgentTasks(t *testing.T) {
	cases := []replayCase{
		{"DEMO-60", "Build a plugin marketplace for the editor", "marketplace", `{"verdict":"not_now","reason":"A marketplace is a second product; the PRD wants the first ten videos shipped."}`, taskmodel.PRDReviewNotNow, taskmodel.StatusSomeday},
		{"DEMO-62", "Rewrite the renderer in Rust", "Rust", `{"verdict":"against","reason":"The PRD rules out rewrites before launch."}`, taskmodel.PRDReviewAgainst, taskmodel.StatusCancelled},
		{"DEMO-65", "Add a team workspace with roles", "workspace", `{"verdict":"not_now","reason":"The PRD is for solo creators."}`, taskmodel.PRDReviewNotNow, taskmodel.StatusSomeday},
		{"DEMO-66", "Support live streaming", "streaming", `{"verdict":"against","reason":"The PRD is for short recorded videos, not live."}`, taskmodel.PRDReviewAgainst, taskmodel.StatusCancelled},
		{"DEMO-68", "Fix the intro render crash on short clips", "crash", `{"verdict":"fits","reason":"A crash blocks the core render flow."}`, taskmodel.PRDReviewFits, taskmodel.StatusTodo},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			w := newWorld()
			w.t.Key, w.t.Title, w.t.Description = c.key, c.title, "Details about "+c.prdWord
			w.answers = []string{c.answer}
			require.NoError(t, run(t, w))
			assert.Equal(t, c.wantState, w.t.PRDReview.State)
			assert.Equal(t, c.wantStatus, w.t.Status)
			assert.True(t, w.t.PRDReview.Applied)
			require.Len(t, w.prompts, 1)
			assert.True(t, strings.Contains(w.prompts[0], c.title), "the model is shown the task")
			assert.Contains(t, w.prompts[0], "short videos for solo creators", "and the PRD")
			require.Len(t, w.comments, 1)
			assert.Contains(t, w.comments[0], w.t.PRDReview.Reason, "the reason is on the task")
		})
	}
}
