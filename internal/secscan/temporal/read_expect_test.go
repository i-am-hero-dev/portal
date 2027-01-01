package temporal

import (
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/modelread"
)

// modelled is a scan that a model reads too, its own checkpoints apart from those of the rules.
func (r *rig) modelled(rules, read string) *model.Scan {
	s := r.on(rules, "x")
	s.Models, s.ReadRepos = true, checkpoints(read, "x")
	return s
}

// modelStep begins a step of a scan that a model reads too: s is what is stored.
func (r *rig) modelStep(s *model.Scan) {
	r.scans.CanAsk = true
	r.step(s)
}

// rules expects the rules to read the commits of shop between these two and to move on.
func (r *rig) rules(from, to string) {
	r.takesFindings()
	r.moves(shop, from, to)
}

func shas(commits []string) []string {
	var out []string
	for _, c := range commits {
		out = append(out, sha(c))
	}
	return out
}

// listed expects the question which of the commits of shop were read; done were.
func (r *rig) listed(commits []string, done ...string) {
	read := map[string]bool{}
	for _, c := range done {
		read[sha(c)] = true
	}
	r.reads.EXPECT().ReadInFull(alice, r.id, shop, shas(commits)).Return(read, nil).Once()
	// site has no new commit.
	r.reads.EXPECT().ReadInFull(alice, r.id, site, []string(nil)).Return(map[string]bool{}, nil).Once()
}

// record is what is stored about a commit of shop, once; nil = no model was asked.
func (r *rig) record(c string, have *model.Read) {
	if have == nil {
		have = &model.Read{}
	}
	r.reads.EXPECT().ReadOf(alice, r.id, shop, sha(c)).Return(have, nil).Once()
}

func (r *rig) fresh(commits ...string) {
	for _, c := range commits {
		r.record(c, nil)
	}
}

// paid matches an answer that was paid at the time of this step, and is as is says.
func (r *rig) paid(is func(*model.Answer) bool) any {
	return mock.MatchedBy(func(a *model.Answer) bool { return a.Call.At.Equal(r.now) && is(a) })
}

// badOnly matches an answer that was not valid.
func badOnly(a *model.Answer) bool { return a.Bad != "" && a.Part == "" }

// badNone matches a valid answer.
func badNone(a *model.Answer) bool { return a.Bad == "" && a.Part != "" }

// noted expects the answers about a commit to be written this many times.
func (r *rig) noted(c string, times int) {
	anyAnswer := func(*model.Answer) bool { return true }
	r.reads.EXPECT().Answered(alice, r.id, shop, sha(c), r.paid(anyAnswer)).Return(nil).Times(times)
}

func (r *rig) done(commits ...string) {
	for _, c := range commits {
		r.reads.EXPECT().CommitRead(alice, r.id, shop, sha(c), r.now).Return(nil).Once()
	}
}

func (r *rig) movesRead(from, to string) {
	r.reads.EXPECT().MoveRead(alice, r.id, 0, 0, shop, sha(from), sha(to)).Return(nil).Once()
}

// costs is the store's sum of the answers since the scan began.
func (r *rig) costs(usd float64) {
	r.reads.EXPECT().Spent(alice, r.id, r.now).Return(usd, false, nil).Once()
}

// readEnds is ends with the price of a scan that a model reads too.
func (r *rig) readEnds(usd float64) {
	r.costs(usd)
	r.ends()
}

// answers are those that were written in this step.
func (r *rig) answers() []*model.Answer {
	r.t.Helper()
	var out []*model.Answer
	for _, args := range calls(r.reads.Calls, "Answered") {
		a, ok := args.Get(4).(*model.Answer)
		require.True(r.t, ok)
		out = append(out, a)
	}
	return out
}

// onlyPart is the id of the one question about a pushed commit.
func (r *rig) onlyPart(c string) string {
	r.t.Helper()
	parts, err := modelread.Parts(r.git.commits[sha(c)].Files)
	require.NoError(r.t, err)
	require.Len(r.t, parts, 1)
	return parts[0].ID
}

// useless is a record with this many useless answers of a model about a commit.
func (r *rig) useless(c, by string, n int) *model.Read {
	have := &model.Read{}
	for range n {
		have.Bad = append(have.Bad, model.BadKey(r.onlyPart(c), by))
	}
	return have
}
