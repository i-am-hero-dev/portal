package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

type codexPast struct {
	comments []*taskmodel.Comment
	runs     []bson.ObjectID
}

func (c codexPast) FindByTaskID(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
	return c.comments, nil
}

func (c codexPast) CodexWorked(context.Context, []bson.ObjectID) ([]bson.ObjectID, error) {
	return c.runs, nil
}

func TestSecondOpinion(t *testing.T) {
	const opus, sonnet = "claude-opus-5-6", "claude-sonnet-5-6"
	end, mid := noon.Add(time.Hour), noon.Add(time.Minute)
	// The author held the task for an hour with Opus, the reviewer is session "r".
	reviewed := func(reviewer ...eventmodel.UsageEntry) *past {
		return &past{
			held: []eventmodel.Interval{{SessionID: "s1", From: noon, To: &end}}, reporter: "r",
			used: []eventmodel.SessionUsage{session("s1", answer(mid, opus, false)), session("r", reviewer...)},
		}
	}
	at := end.Add(time.Hour)
	byAgent := func(id string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: id, AuthorType: string(actor.TypeAgent), CreatedAt: at, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaA}}
	}
	codexDid := []*taskmodel.Comment{{AuthorID: "tok#codex-1", Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}}}
	for name, tc := range map[string]struct {
		past  *past
		codex codexPast
		by    *taskmodel.Comment
		row   bool   // the head is the last of too many merges in a row
		why   string // "" = it counts
	}{
		"a person":                            {by: &taskmodel.Comment{AuthorID: "alice", AuthorType: string(actor.TypeUser)}},
		"a reviewer iamhero picked":           {by: &taskmodel.Comment{AuthorID: "reviewer", AuthorType: string(actor.TypeSystem)}},
		"Codex":                               {by: byAgent("tok#codex-2")},
		"Codex on the work of a Codex":        {by: byAgent("tok#codex-2"), codex: codexPast{comments: codexDid}, why: "Codex session did part"},
		"Codex on the work of a hosted Codex": {by: byAgent("tok#codex-2"), codex: codexPast{runs: []bson.ObjectID{bson.NewObjectID()}}, why: "Codex session did part"},
		"another model":                       {past: reviewed(), by: byAgent("tok#1"), why: "does not know the model of the session"},
		"no session behind it":                {past: &past{}, by: byAgent("tok#1"), why: "does not know the model of the session"},
		"the author's model":                  {past: reviewed(answer(at.Add(-time.Minute), opus, false)), by: byAgent("tok#1"), why: "did the work too"},
		"the last answer before it counts":    {past: reviewed(answer(at.Add(-time.Hour), opus, false), answer(at.Add(-time.Minute), sonnet, false), answer(at.Add(-time.Second), opus, true), answer(at.Add(time.Minute), opus, false)), by: byAgent("tok#1")},
		"too many merges in a row":            {past: reviewed(answer(at.Add(-time.Minute), sonnet, false)), by: byAgent("tok#1"), row: true, why: "does not know which models did the work"},
		"nobody knows who did the work":       {past: &past{reporter: "r", used: []eventmodel.SessionUsage{session("r", answer(at.Add(-time.Minute), sonnet, false))}}, by: byAgent("tok#1"), why: "does not know which models did the work"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.past == nil {
				tc.past = &past{}
			}
			w := &Workers{Intervals: tc.past, Usage: usedBy{tc.past}, HandOvers: tc.past, Activity: tc.past.activity(t), Tokens: tc.past, Runs: tc.past}
			commits := finder{&world{commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: mid, WorkUnknown: tc.row}}}}}
			s := &SecondOpinion{Workers: w, Commits: commits, Comments: tc.codex, Codex: tc.codex}
			why, err := s.Missing(tenant.Set(t.Context(), "alice"), demoTask(), "acme/shop", shaA, tc.by)
			require.NoError(t, err)
			if tc.why == "" {
				assert.Empty(t, why)
				return
			}
			assert.Contains(t, why, tc.why)
		})
	}
}

// usedBy answers for the asked sessions only, as the store does.
type usedBy struct{ *past }

func (u usedBy) UsageBySessions(_ context.Context, ids []string, _ eventmodel.UsageRange) ([]eventmodel.SessionUsage, error) {
	var out []eventmodel.SessionUsage
	for _, s := range u.used {
		for _, id := range ids {
			if s.SessionID == id {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// iamhero chose the model of a hosted Claude reviewer by who did the work. Its usage is
// not known yet when it says ok. The name alone is no proof.
func TestSecondOpinion_AHostedClaudeReviewer(t *testing.T) {
	run, asked := bson.NewObjectID(), bson.ObjectID{}
	c := &taskmodel.Comment{AuthorID: "tok#claude-run-" + run.Hex(), AuthorType: string(actor.TypeAgent), CreatedAt: noon, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaA}}
	for ours, why := range map[bool]string{true: "", false: "does not know the model of the session"} {
		nobody := &past{}
		s := &SecondOpinion{Workers: &Workers{Intervals: nobody, Usage: nobody, HandOvers: nobody, Activity: nobody.activity(t), Tokens: nobody, Runs: nobody}, Picked: func(_ context.Context, _ *taskmodel.Task, id bson.ObjectID) (bool, error) {
			asked = id
			return ours, nil
		}}
		got, err := s.Missing(tenant.Set(t.Context(), "alice"), demoTask(), "acme/shop", shaA, c)
		require.NoError(t, err)
		assert.Equal(t, run, asked)
		if why == "" {
			assert.Empty(t, got)
		} else {
			assert.Contains(t, got, why)
		}
	}
}
