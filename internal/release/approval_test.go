package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

// b was sent back and is approved at minute 5; c, newer work of the same task, has no
// ok. Then something else happens.
func TestJudge_APersonsApprovalOutlivesALaterBack(t *testing.T) {
	approval := func(by actor.Type, minute int) model.Mark {
		return model.Mark{ID: bson.NewObjectID(), Kind: model.KindApproval, SHA: sha("b"), At: at(minute), ByType: by}
	}
	back := func(letter string, minute int) Verdict {
		return Verdict{TaskKey: "DEMO-A", SHA: sha(letter), At: at(minute)}
	}
	person, agent := approval(actor.TypeUser, 5), approval(actor.TypeAgent, 5)
	withdrawn, over := person, at(8)
	withdrawn.ClearedAt = &over
	hold := model.Mark{ID: bson.NewObjectID(), Kind: model.KindHold, SHA: sha("b"), At: at(8)}
	const later = "a later review sent DEMO-A back ("
	for name, c := range map[string]struct {
		marks     []model.Mark
		later     []Verdict
		noTask    bool
		candidate string
		why       Reason   // of what holds b
		notes     []string // of each mark, a hold has none
		detail    string   // of what holds b
	}{
		"nothing more":                    {marks: []model.Mark{person}, candidate: "b", notes: []string{"Counts until it is withdrawn: a person gave it."}},
		"a back at the same commit":       {marks: []model.Mark{person}, later: []Verdict{back("b", 7)}, candidate: "b", notes: []string{"Still counts, although " + later}},
		"a back at the newer commit":      {marks: []model.Mark{person}, later: []Verdict{back("c", 7)}, candidate: "b", notes: []string{"Still counts, although " + later}},
		"a back that names no commit":     {marks: []model.Mark{person}, later: []Verdict{{TaskKey: "DEMO-A", At: at(7)}}, candidate: "b", notes: []string{"Counts until it is withdrawn: a person gave it."}},
		"an agent, nothing more":          {marks: []model.Mark{agent}, candidate: "b", notes: []string{"Counts. A later review "}},
		"from before the type was kept":   {marks: []model.Mark{approval("", 5)}, later: []Verdict{back("b", 7)}, candidate: "b", notes: []string{"Still counts, "}},
		"an agent approved it":            {marks: []model.Mark{agent}, later: []Verdict{back("b", 7)}, why: ReasonBack, notes: []string{"Does not count any more: " + later}, detail: "The \"back\" of DEMO-A at 2026-12-01 10:07 UTC cancelled the approval that an agent gave at 2026-12-01 10:05 UTC"},
		"the same, an ok of nobody known": {marks: []model.Mark{agent}, later: []Verdict{back("b", 7), {TaskKey: "DEMO-A", SHA: sha("b"), OK: true, Unknown: true, At: at(8)}}, why: ReasonBack, notes: []string{"Does not count any more: " + later}, detail: "does not know which session gave it. The \"back\" of DEMO-A at 2026-12-01 10:07 UTC cancelled "},
		"an agent did so too, later":      {marks: []model.Mark{person, approval(actor.TypeAgent, 6)}, later: []Verdict{back("b", 7)}, candidate: "b", notes: []string{"Still counts, ", "Does not count any more: "}},
		"an agent did so too, before":     {marks: []model.Mark{approval(actor.TypeAgent, 4), person}, later: []Verdict{back("b", 7)}, candidate: "b", notes: []string{"Does not count any more: ", "Still counts, "}},
		"withdrawn":                       {marks: []model.Mark{withdrawn}, later: []Verdict{back("b", 7)}, why: ReasonBack},
		"a hold":                          {marks: []model.Mark{person, hold}, later: []Verdict{back("b", 7)}, why: ReasonHold, notes: []string{"Does not count while the commit is on hold"}},
		"it names no task":                {marks: []model.Mark{person}, later: []Verdict{back("b", 7)}, noTask: true, candidate: "b", notes: []string{"Still counts, "}},
		"it names no task, an agent":      {marks: []model.Mark{agent}, later: []Verdict{back("b", 7)}, noTask: true, why: ReasonBack, notes: []string{"Does not count any more: "}, detail: "The \"back\" of DEMO-A at 2026-12-01 10:07 UTC cancelled the approval that an agent gave at 2026-12-01 10:05 UTC"},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("bc")
			l.Commits[0].Keys, l.Commits[1].Keys = []string{"DEMO-A"}, []string{"DEMO-A"}
			if c.noTask {
				l.Commits[0].Keys = nil
			}
			f := facts(l, append([]Verdict{back("b", 1)}, c.later...)...)
			f.Marks = c.marks
			a, all := Decide(f)
			require.NotNil(t, a.Blocked)
			if c.candidate != "" {
				require.NotNil(t, a.Candidate)
				assert.Equal(t, c.candidate, a.Candidate.Title)
				assert.Equal(t, "c", a.Blocked.Commit.Title, "the newer work waits for its own review")
			} else {
				assert.Nil(t, a.Candidate)
				assert.Equal(t, "b", a.Blocked.Commit.Title)
				assert.Equal(t, c.why, a.Blocked.Reason)
				assert.Contains(t, a.Blocked.Detail, c.detail)
			}
			st := &State{Line: l, Marks: f.Marks, Standings: all}
			ships := false
			for i := range f.Marks {
				counts, note, known := st.ApprovalCounts(&f.Marks[i])
				require.Equal(t, i < len(c.notes), known, "each open approval has an answer")
				if known {
					assert.Contains(t, note, c.notes[i])
					ships = ships || counts
				}
			}
			assert.Equal(t, c.candidate != "", ships)
		})
	}
}

// What is said of an agent's approval of b is what a release of b alone would do: that
// something else lets b ship, together with c or on a later ok at b, does not bring the
// approval back.
func TestApprovalCounts_AgreesWithTheDecision(t *testing.T) {
	agent := model.Mark{ID: bson.NewObjectID(), Kind: model.KindApproval, SHA: sha("b"), At: at(2), ByType: actor.TypeAgent}
	onPage := agent
	onPage.TaskKey = "DEMO-A"
	page := func(letter, key string, by actor.Type, minute int) model.Mark {
		return model.Mark{ID: bson.NewObjectID(), Kind: model.KindApproval, SHA: sha(letter), TaskKey: key, At: at(minute), ByType: by}
	}
	back := func(key string) Verdict { return Verdict{TaskKey: key, SHA: sha("b"), At: at(4)} }
	ok := func(letter string) Verdict { return Verdict{TaskKey: "DEMO-A", SHA: sha(letter), OK: true, At: at(5)} }
	codex := func(letter string) Verdict {
		v := ok(letter)
		v.Codex = true
		return v
	}
	noTask := func(l *model.Line) { l.Commits[1].Keys = nil }
	two := func(l *model.Line) { l.Commits[1].Keys = []string{"DEMO-A", "DEMO-B"} }
	const earlier = "still covers the earlier commits of DEMO-A"
	for name, c := range map[string]struct {
		change func(l *model.Line)
		marks  []model.Mark
		later  []Verdict
		counts bool
		ships  bool // with c
		onOk   bool // b ships alone too, and not on the approval
		block  string
		says   string
		not    string
	}{
		"nothing more":                          {marks: []model.Mark{agent}, counts: true, ships: true, says: "Counts. "},
		"sent back":                             {marks: []model.Mark{agent}, later: []Verdict{back("DEMO-A")}, not: "helps only"},
		"a person approved the task at c":       {marks: []model.Mark{agent, page("c", "DEMO-A", actor.TypeUser, 3)}, later: []Verdict{back("DEMO-A")}, ships: true},
		"a person approved it at b, later":      {marks: []model.Mark{agent, page("b", "DEMO-A", actor.TypeUser, 5)}, later: []Verdict{back("DEMO-A")}, ships: true},
		"an agent approved the task at c":       {marks: []model.Mark{agent, page("c", "DEMO-A", actor.TypeAgent, 3)}, later: []Verdict{back("DEMO-A")}},
		"an ok at c answers it":                 {marks: []model.Mark{agent}, later: []Verdict{back("DEMO-A"), ok("c")}, ships: true, says: "helps only a release that has the commit of that ok too"},
		"an ok at b answers it":                 {marks: []model.Mark{agent}, later: []Verdict{back("DEMO-A"), ok("b")}, ships: true, onOk: true, says: "A later ok answers that review: the commit may ship on that ok, not on this approval.", not: "helps only"},
		"the same, it names no task":            {change: noTask, marks: []model.Mark{agent}, later: []Verdict{back("DEMO-A"), codex("b")}, ships: true, onOk: true, says: "the commit may ship on that ok"},
		"the same, given on the page":           {marks: []model.Mark{onPage}, later: []Verdict{back("DEMO-A"), ok("b")}, ships: true, onOk: true, says: "the commit may ship on that ok", not: earlier},
		"an agent approved it again after that": {marks: []model.Mark{agent, page("b", "", actor.TypeAgent, 6)}, later: []Verdict{back("DEMO-A"), ok("b")}, ships: true, says: "Does not count any more", not: "ok"},
		"an ok before the back at later work":   {change: func(l *model.Line) { l.Commits[2].HasCode = true }, marks: []model.Mark{agent}, later: []Verdict{{TaskKey: "DEMO-A", SHA: sha("b"), OK: true, At: at(3)}, {TaskKey: "DEMO-A", SHA: sha("c"), At: at(4)}}, counts: true, ships: true, says: "Counts. "},
		"the ok is about one of its two tasks":  {change: two, marks: []model.Mark{agent}, later: []Verdict{back("DEMO-A"), ok("b")}, says: "Does not count any more", not: "ok", block: "no review of DEMO-B covers this commit. The \"back\" of DEMO-A at 2026-12-01 10:04 UTC cancelled the approval"},
		"the other one was sent back before it": {change: two, marks: []model.Mark{agent}, later: []Verdict{{TaskKey: "DEMO-B", SHA: sha("b"), At: at(1)}, back("DEMO-A"), ok("b")}, says: "Does not count any more", not: "ok", block: "the newest review of DEMO-B sent it back. The \"back\" of DEMO-A at 2026-12-01 10:04 UTC cancelled the approval"},
		"a person's, an ok at b answers it":     {marks: []model.Mark{page("b", "", actor.TypeUser, 2)}, later: []Verdict{back("DEMO-A"), ok("b")}, counts: true, ships: true, says: "a person gave it"},
		"it changes only texts":                 {change: func(l *model.Line) { l.Commits[1].TextOnly = true }, marks: []model.Mark{agent}, later: []Verdict{back("DEMO-A")}, counts: true, ships: true, says: "nothing of this commit is deployed"},
		"the deploy ships nothing of it":        {change: func(l *model.Line) { l.Commits[1].NotInDeploy = "runner" }, marks: []model.Mark{agent}, later: []Verdict{back("DEMO-A")}, counts: true, ships: true, says: "nothing of this commit is deployed"},
		"another of its tasks was sent back":    {change: two, marks: []model.Mark{agent, page("c", "DEMO-A", actor.TypeUser, 3)}, later: []Verdict{back("DEMO-B")}, not: earlier},
		"the same, given on the page of one":    {change: two, marks: []model.Mark{onPage}, later: []Verdict{back("DEMO-B")}, says: earlier},
		"on the page, later work sent back":     {change: func(l *model.Line) { l.Commits[2].HasCode = true }, marks: []model.Mark{onPage}, later: []Verdict{{TaskKey: "DEMO-A", SHA: sha("c"), At: at(4)}}, counts: true, ships: true, says: "Counts. "},
		"on the page, the task was sent back":   {marks: []model.Mark{onPage}, later: []Verdict{back("DEMO-A")}, not: earlier},
		"a person approved another task's work": {marks: []model.Mark{agent, page("c", "DEMO-B", actor.TypeUser, 3)}, later: []Verdict{back("DEMO-A")}},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("abc")
			for i := range l.Commits {
				l.Commits[i].Keys = []string{"DEMO-A"}
			}
			if c.change != nil {
				c.change(l)
			}
			f := facts(l, c.later...)
			f.Marks = c.marks
			a, all := Decide(f)
			st, b := &State{Line: l, Answer: a, Marks: f.Marks, Standings: all}, &all[1]
			counts, note, known := st.ApprovalCounts(&c.marks[0])
			require.True(t, known)
			assert.Equal(t, c.counts, counts, note)
			assert.Equal(t, c.ships, b.Block == nil)
			assert.Contains(t, note, c.says)
			if c.not != "" {
				assert.NotContains(t, note, c.not)
			}
			if c.block != "" && assert.NotNil(t, b.Block) {
				assert.Contains(t, b.Block.Detail, c.block)
			}
			if len(c.marks) == 1 {
				assert.Equal(t, counts || c.onOk, newReviews(f).block(1, 1) == nil, "when c is red, b ships only if its approval counts or an ok is about b")
				assert.Equal(t, !counts, b.Lapsed())
			}
		})
	}
}
