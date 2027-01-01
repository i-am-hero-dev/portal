package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/tenant"
)

// Codex is an author also where iamhero cannot tell which of its sessions or models it was.
func TestAuthors_CodexWithoutItsModel(t *testing.T) {
	const opus = "claude-opus-5-6"
	end := noon.Add(time.Hour)
	mid, before, after := noon.Add(time.Minute), noon.Add(-10*time.Minute), end.Add(time.Minute)
	held := func(id string) eventmodel.Interval { return eventmodel.Interval{SessionID: id, From: noon, To: &end} }
	// cut is usage of which not all arrived.
	cut := func(id string, us ...eventmodel.UsageEntry) eventmodel.SessionUsage {
		u := session(id, us...)
		u.Known = false
		return u
	}
	minute := answer(mid.Add(-time.Minute), "gpt-6", false)
	claim := func(to time.Time) []eventmodel.Interval {
		return []eventmodel.Interval{{SessionID: "codex-1", From: noon.Add(-time.Hour), To: &to}}
	}
	claude := session("s1", answer(mid, opus, false), answer(after, opus, false))
	open := eventmodel.Interval{SessionID: "codex-1", From: noon}
	unnamed := answer(minute.At, "", false)
	handed := HandOver{At: end, By: []Reporter{{ID: "tok#x", At: end, Codex: true}}}
	for name, tc := range map[string]struct {
		p    past
		want Authors // empty = not known
	}{
		"a Codex session without usage, Claude made the commit": {
			past{held: []eventmodel.Interval{held("codex-1"), held("s1")}, used: []eventmodel.SessionUsage{session("s1", answer(mid, opus, false), answer(after, opus, false))}},
			Authors{Main: []string{"codex", opus}},
		},
		"a Codex session whose usage is cut": {
			past{held: []eventmodel.Interval{held("codex-1"), held("s1")}, used: []eventmodel.SessionUsage{session("codex-1"), session("s1", answer(mid, opus, false), answer(after, opus, false))}},
			Authors{Main: []string{"codex", opus}},
		},
		"a Codex session without usage made the commit": {
			past{held: []eventmodel.Interval{held("codex-1")}}, Authors{Main: []string{"codex"}},
		},
		"a Codex session without usage let the task go before the commit": {
			p: past{held: []eventmodel.Interval{{SessionID: "codex-1", From: noon.Add(-time.Hour), To: &before}}},
		},
		"a Codex session without usage only handed over a commit that nobody reported": {
			p: past{
				held: []eventmodel.Interval{{SessionID: "s1", From: noon.Add(-time.Hour), To: &before}}, reporter: "codex-1",
				used:   []eventmodel.SessionUsage{session("s1", answer(before.Add(-time.Minute), opus, false))},
				handed: HandOver{At: end, By: []Reporter{{ID: "tok#x", At: end, Codex: true}}},
			},
		},
		"a Codex session without usage that never ended its claim": {
			p: past{held: []eventmodel.Interval{{SessionID: "codex-1", From: noon}}},
		},
		"cut Codex usage, a reporter only": {
			p: past{
				reporter: "codex-1", used: []eventmodel.SessionUsage{cut("codex-1", minute)},
				handed: HandOver{At: end, By: []Reporter{{ID: "tok#x", At: end, Codex: true}}},
			},
		},
		"cut Codex usage, a claim still open": {
			p: past{held: []eventmodel.Interval{open}, used: []eventmodel.SessionUsage{cut("codex-1", minute)}},
		},
		"cut Codex usage, a claim that covers the commit": {
			past{held: claim(end), used: []eventmodel.SessionUsage{cut("codex-1", minute)}}, Authors{Main: []string{"codex"}},
		},
		"cut Codex usage, a claim that ended a minute before the commit": {
			past{held: claim(mid.Add(-time.Minute)), used: []eventmodel.SessionUsage{cut("codex-1", minute)}}, Authors{Main: []string{"codex"}},
		},
		"cut Codex usage, a claim that ended earlier than that": {
			p: past{held: claim(mid.Add(-time.Minute - time.Second)), used: []eventmodel.SessionUsage{cut("codex-1", minute)}},
		},
		"Claude made the commit, then an unproven Codex": {
			past{held: []eventmodel.Interval{held("s1"), open}, used: []eventmodel.SessionUsage{claude, cut("codex-1", minute)}},
			Authors{Main: []string{"codex", opus}},
		},
		"an unproven Codex, then Claude who made the commit": {
			past{held: []eventmodel.Interval{open, held("s1")}, used: []eventmodel.SessionUsage{claude, cut("codex-1", minute)}},
			Authors{Main: []string{"codex", opus}},
		},
		"whole usage with no model, a reporter only": {
			past{reporter: "codex-1", used: []eventmodel.SessionUsage{session("codex-1", unnamed)}, handed: handed}, Authors{Main: []string{"codex"}},
		},
		"whole usage with no model, a claim still open": {
			past{held: []eventmodel.Interval{open}, used: []eventmodel.SessionUsage{session("codex-1", unnamed)}}, Authors{Main: []string{"codex"}},
		},
		"whole usage with no model, a claim that covers the commit": {
			past{held: claim(end), used: []eventmodel.SessionUsage{session("codex-1", unnamed)}}, Authors{Main: []string{"codex"}},
		},
		"whole usage of a helper only, a claim still open": {
			past{held: []eventmodel.Interval{open}, used: []eventmodel.SessionUsage{session("codex-1", answer(minute.At, "", true))}}, Authors{Main: []string{"codex"}},
		},
		"whole usage, the first answer just after the hand-over": {
			past{reporter: "codex-1", used: []eventmodel.SessionUsage{session("codex-1", answer(mid.Add(5*time.Second), "gpt-6", false))}, handed: HandOver{At: mid, By: []Reporter{{ID: "tok#x", At: mid, Codex: true}}}},
			Authors{Main: []string{"codex"}},
		},
		"handed over once by Codex that gave no session": {
			past{
				held: []eventmodel.Interval{held("s1")}, used: []eventmodel.SessionUsage{session("s1", answer(mid, opus, false), answer(after, opus, false))},
				handed: HandOver{At: end, By: []Reporter{{ID: "tok", At: noon, Codex: true}}},
			},
			Authors{Main: []string{"codex", opus}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := &tc.p
			got, err := (&Workers{Intervals: p, Usage: p, HandOvers: p, Activity: p.activity(t), Tokens: p, Runs: p}).Authors(tenant.Set(t.Context(), "alice"), &Record{TaskID: bson.NewObjectID(), CommittedAt: mid, CreatedAt: end})
			if len(tc.want.Main) == 0 {
				require.ErrorIs(t, err, ErrAuthorUnknown)
				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, tc.want.Main, got.Main)
			assert.Empty(t, got.Helpers)
		})
	}
}
