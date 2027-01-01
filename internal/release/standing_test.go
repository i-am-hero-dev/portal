package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

func judged(f *Facts) []Standing {
	a := Judge(f)
	return Standings(f, &a)
}

// b may ship, c has no review, d is fine itself and waits for c.
func TestStandings_EachCommitHasItsOwnState(t *testing.T) {
	got := judged(facts(line("bcd"), verdict("b", true, 1), verdict("d", true, 2)))
	require.Len(t, got, 3)
	assert.True(t, got[0].MayShip)
	assert.Equal(t, []string{"DEMO-B"}, got[0].Tasks)
	assert.Equal(t, ReasonNoReview, got[1].Block.Reason)
	assert.True(t, got[1].Block.Approvable())
	assert.Nil(t, got[1].After, "it is the first one that is held")
	assert.False(t, got[2].MayShip)
	assert.Nil(t, got[2].Block)
	assert.Equal(t, "c", got[2].After.Title)
}

// The ok of b was given at d, so b goes only together with it: its checks are green.
func TestStandings_WaitsForALaterCommit(t *testing.T) {
	l := line("bcd")
	l.Commits[2].Keys = []string{"DEMO-B"}
	got := judged(facts(l, Verdict{TaskKey: "DEMO-B", SHA: sha("d"), OK: true, At: at(1)}))
	assert.False(t, got[0].MayShip)
	assert.Nil(t, got[0].Block)
	assert.Nil(t, got[0].After)
	assert.True(t, got[0].Green)
}

func TestStanding_BulkLeavesOutWhatNeedsADecision(t *testing.T) {
	mark := &model.Mark{}
	for want, list := range map[bool][]Standing{
		true:  {{Block: &Block{Reason: ReasonNoReview}}, {Block: &Block{Reason: ReasonNoTask}}},
		false: {{Block: &Block{Reason: ReasonBack}}, {Block: &Block{Reason: ReasonHold}, Hold: mark}, {Block: &Block{Reason: ReasonProduction}}, {Approval: mark}, {}, {MayShip: true}},
	} {
		for i := range list {
			assert.Equal(t, want, list[i].Bulk(), "%v %d", want, i)
			assert.Equal(t, list[i].Block == nil && list[i].Approval == nil, list[i].Ready(), "%v %d", want, i)
		}
	}
}

func TestStandings_ApprovalAndHold(t *testing.T) {
	f := facts(line("bc"), verdict("c", true, 1))
	f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("b"), At: at(2)}, {Kind: model.KindHold, SHA: sha("c"), Reason: "count first", At: at(3)}}
	got := judged(f)
	assert.True(t, got[0].MayShip)
	assert.NotNil(t, got[0].Approval)
	assert.Equal(t, ReasonHold, got[1].Block.Reason)
	assert.NotNil(t, got[1].Hold)
	assert.False(t, got[1].Block.Approvable(), "a hold is cleared, not approved over")
}

func TestStandings_WaitsForChecksAndUnknownProduction(t *testing.T) {
	l := line("b")
	l.Commits[0].Checks = nil
	got := judged(facts(l, verdict("b", true, 1)))
	assert.False(t, got[0].MayShip)
	assert.Nil(t, got[0].Block)
	assert.Nil(t, got[0].After)

	l = line("b")
	l.Base = sha("9") // a deploy was reported, the commits after it are not read yet
	got = judged(facts(l, verdict("b", true, 1)))
	assert.Equal(t, ReasonProduction, got[0].Block.Reason)
	assert.False(t, got[0].Block.Approvable())
	assert.Empty(t, Standings(&Facts{}, &Answer{}))
}

// What an ok accepts is what Judge lets ship on it, the merge commit of the
// reviewed pull request too.
func TestState_SpeaksFor(t *testing.T) {
	l := line("abcd")
	l.Commits[2].Keys = l.Commits[0].Keys // c is a later commit of a's task
	s := &State{Line: l, Merges: []Merge{
		{TaskKey: "DEMO-A", SHA: sha("d"), Head: sha("c")}, {TaskKey: "DEMO-A", SHA: sha("d"), Head: sha("f")},
	}}
	s.Line.Commits[3].Keys = nil
	for name, c := range map[string]struct {
		key, sha string
		want     []string
	}{
		"the commits it is built on, and the merge": {"DEMO-A", sha("c")[:8], []string{sha("a"), sha("c"), sha("d")}},
		"not the later ones":                        {"DEMO-A", sha("a"), []string{sha("a")}},
		"not those of another task":                 {"DEMO-B", sha("c"), []string{sha("b")}},
		"the head of a squash merge":                {"DEMO-A", sha("f"), nil},
		"a commit that was not read":                {"DEMO-A", "9999999", nil},
	} {
		assert.Equal(t, c.want, s.SpeaksFor(c.key, c.sha), name)
	}
	assert.Nil(t, (&State{}).SpeaksFor("DEMO-A", sha("a")), "no deploy marker yet")
}

// One commit of several tasks: each task has its own answer.
func TestStanding_LacksIsAboutOneTask(t *testing.T) {
	l := line("b")
	l.Commits[0].Keys = []string{"DEMO-B", "DEMO-C", "DEMO-D"}
	unknown, back := verdict("b", true, 1), verdict("b", false, 1)
	unknown.TaskKey, unknown.Unknown = "DEMO-D", true
	got := judged(facts(l, verdict("b", true, 1), unknown))[0]
	assert.False(t, got.Lacks("DEMO-B", false), "it has its ok")
	assert.True(t, got.Lacks("DEMO-C", false))
	assert.True(t, got.Lacks("DEMO-D", false), "its ok does not count")
	assert.False(t, got.Lacks("DEMO-Z", false), "the commit does not name it")

	got = judged(facts(l, back, unknown))[0]
	assert.Equal(t, ReasonBack, got.Block.Reason)
	assert.False(t, got.Lacks("DEMO-B", false), "it was sent back")
	assert.True(t, got.Lacks("DEMO-D", false), "the back of another task does not hide it")

	l.Commits[0].Keys = nil
	assert.True(t, judged(facts(l))[0].Lacks("DEMO-Z", true), "any task can give the ok")
	assert.False(t, judged(facts(l))[0].Lacks("DEMO-Z", false), "the ok of another model would not count")
	assert.False(t, (&Standing{}).Lacks("DEMO-B", false))
}
