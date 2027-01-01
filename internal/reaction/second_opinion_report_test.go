package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// Both families: a session of the author's model reads no report, another one does. Unknown
// authors refuse an open session, Codex too.
func TestSecondOpinion_OfReport(t *testing.T) {
	hostedCodex := runnermodel.CommitReviewer(bson.NewObjectID())
	const opus, sonnet = "claude-opus-5-6", "claude-sonnet-5-6"
	end, mid := noon.Add(time.Hour), noon.Add(time.Minute)
	at := end.Add(time.Hour)
	// The author held the task for an hour with Opus and handed it over at its end.
	reviewed := func(model string) *past {
		return &past{
			held: []eventmodel.Interval{{SessionID: "s1", From: noon, To: &end}}, reporter: "r",
			handed: HandOver{At: end},
			used:   []eventmodel.SessionUsage{session("s1", answer(mid, opus, false), answer(end, opus, false)), session("r", answer(at.Add(-time.Minute), model, false))},
		}
	}
	// A Codex session held the task, and no comment or run of the task says so.
	codexHeld := func(used ...eventmodel.SessionUsage) *past {
		return &past{held: []eventmodel.Interval{{SessionID: "codex-1", From: noon, To: &end}}, handed: HandOver{At: end}, used: used}
	}
	codexDid := codexPast{comments: []*taskmodel.Comment{{AuthorID: "tok#codex-1", Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}}}}
	for name, tc := range map[string]struct {
		past    *past
		codex   codexPast
		session string
		picked  bool   // iamhero started the run of the session
		why     string // "" = it may read
	}{
		"Opus on the work of Opus":    {past: reviewed(opus), why: "did the work too"},
		"Sonnet on the work of Opus":  {past: reviewed(sonnet)},
		"a named Opus session":        {past: reviewed(opus), session: "r", why: "did the work too"},
		"Codex on the work of Claude": {past: reviewed(opus), session: "codex-2"},
		"Codex by its models":         {past: codexHeld(session("codex-1", answer(mid, "gpt-5.6-codex", false), answer(end, "gpt-5.6-codex", false))), session: "codex-2", why: "Codex did part"},
		"Codex by its session alone":  {past: codexHeld(), session: "codex-2", why: "Codex did part"},
		"Codex, authors unknown":      {past: &past{}, session: "codex-2", why: "does not know which models"},
		"a hosted Codex, unknown":     {past: &past{}, session: hostedCodex, picked: true},
		"a made-up run id":            {past: &past{}, session: hostedCodex, why: "does not know which models"},
		"Codex on the work of Codex":  {past: &past{}, session: "codex-2", codex: codexDid, why: "Codex session did part"},
		"a hosted Codex did it":       {past: &past{}, session: "codex-2", codex: codexPast{runs: []bson.ObjectID{bson.NewObjectID()}}, why: "Codex session did part"},
		"a model nobody knows":        {past: &past{}, why: "does not know the model"},
	} {
		t.Run(name, func(t *testing.T) {
			w := &Workers{Intervals: tc.past, Usage: usedBy{tc.past}, HandOvers: tc.past, Activity: tc.past.activity(t), Tokens: tc.past, Runs: tc.past}
			s := &SecondOpinion{Workers: w, Comments: tc.codex, Codex: tc.codex}
			s.PickedCodex = func(context.Context, *taskmodel.Task, bson.ObjectID) (bool, error) { return tc.picked, nil }
			why, err := s.OfReport(tenant.Set(t.Context(), "alice"), demoTask(), "tok#1", tc.session, at)
			require.NoError(t, err)
			if tc.why == "" {
				assert.Empty(t, why)
				return
			}
			assert.Contains(t, why, tc.why)
		})
	}
}
