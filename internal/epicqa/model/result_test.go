package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sha = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"

func round() *Round {
	return &Round{
		EpicKey: "DEMO-1", SHA: sha, State: StateWalking, Roles: []Role{{Name: "owner", Login: "/demo"}, {Name: "member", Login: "/demo?as=member"}},
		Contract: Contract{Items: []Item{{ID: "description"}, {ID: "S1"}, {ID: "S2"}}},
	}
}

func finding(kind, item, issue string) Finding {
	f := Finding{Kind: kind, Role: "owner", Step: "save an empty title", Item: item, Issue: issue, What: "it is saved", Evidence: "HTTP 200", Caught: "no"}
	if kind == KindGap {
		f.Question, f.Proposal = "Is an empty title right?", "No, refuse it."
	}
	return f
}

func result(fs ...Finding) *Result {
	return &Result{Commit: sha, Walked: []Walked{{Role: "owner", Steps: []string{"opened /"}}, {Role: "member", Steps: []string{"opened /"}}}, Findings: fs}
}

func TestAccept_TwoDefectsUnderOneScenarioStayTwo(t *testing.T) {
	r := round()
	end, err := r.Accept(result(finding(KindDefect, "S1", "empty-title"), finding(KindDefect, "S1", "no-error-shown"), finding(KindBeyond, "S2", "dark-mode")))
	require.NoError(t, err)
	assert.Equal(t, StateFound, end.State)
	assert.Equal(t, "DEMO-1/defect/S1/empty-title", end.Findings[0].Key)
	assert.Equal(t, "DEMO-1/defect/S1/no-error-shown", end.Findings[1].Key)

	next := round()
	next.After, next.Open = 1, (&Round{Findings: end.Findings}).StillOpen()
	require.Len(t, next.Open, 2, "an idea is not open")
	res := result()
	res.Rechecks = []Recheck{{Key: next.Open[0].Key, State: RecheckClosed, Evidence: "HTTP 422"}, {Key: next.Open[1].Key, State: RecheckOpen, Evidence: "HTTP 200"}}
	end, err = next.Accept(res)
	require.NoError(t, err)
	assert.Equal(t, StateFound, end.State, "one of the two is fixed")
	next.Rechecks = end.Rechecks
	require.Len(t, next.StillOpen(), 1)
	assert.Equal(t, "DEMO-1/defect/S1/no-error-shown", next.StillOpen()[0].Key)
}

func TestAccept_OnlyBeyondAndNoiseIsAPass(t *testing.T) {
	end, err := round().Accept(result(finding(KindBeyond, "S1", "a"), finding(KindNoise, "S1", "a")))
	require.NoError(t, err)
	assert.Equal(t, StatePassed, end.State)
	assert.Len(t, end.Findings, 2)
}

func TestAccept_NotWalkedIsNoPass(t *testing.T) {
	end, err := round().Accept(&Result{NotRun: "member could not sign in", Findings: []Finding{finding(KindDefect, "S1", "a")}})
	require.NoError(t, err)
	assert.Equal(t, StateNotRun, end.State)
	assert.Equal(t, "member could not sign in", end.Reason)
	assert.Empty(t, end.Findings)
}

func TestAccept_Refused(t *testing.T) {
	good := finding(KindDefect, "S1", "empty-title")
	with := func(change func(*Finding)) *Result {
		f := good
		change(&f)
		return result(f)
	}
	for name, c := range map[string]struct {
		res  *Result
		want string
	}{
		"a short commit":           {&Result{Commit: sha[:39]}, "the full id"},
		"a longer commit":          {&Result{Commit: sha + "a"}, "the full id"},
		"no commit":                {&Result{Commit: strings.Repeat("g", 40), Walked: result().Walked}, "the full id"},
		"a blank commit":           {&Result{Commit: "  ", Walked: result().Walked}, "the full id"},
		"nothing at all":           {&Result{}, "the full id"},
		"a role not walked":        {&Result{Commit: sha, Walked: []Walked{{Role: "owner", Steps: []string{"x"}}}}, "as the role member"},
		"a role without steps":     {&Result{Commit: sha, Walked: []Walked{{Role: "owner"}}}, "needs 1 to 100 steps"},
		"walked as somebody else":  {&Result{Commit: sha, Walked: []Walked{{Role: "admin", Steps: []string{"x"}}}}, "no role of the round"},
		"unknown kind":             {with(func(f *Finding) { f.Kind = "bug" }), "the kind must be"},
		"unknown role":             {with(func(f *Finding) { f.Role = "admin" }), "no role of the round"},
		"no contract line":         {with(func(f *Finding) { f.Item = "S11" }), "no line of the contract"},
		"caught not said":          {with(func(f *Finding) { f.Caught = "" }), "caught must be"},
		"issue as a sentence":      {with(func(f *Finding) { f.Issue = "Empty title" }), "the issue must be"},
		"issue too long":           {with(func(f *Finding) { f.Issue = strings.Repeat("a", 61) }), "the issue must be"},
		"no evidence":              {with(func(f *Finding) { f.Evidence = " " }), "evidence needs"},
		"no step":                  {with(func(f *Finding) { f.Step = "" }), "step needs"},
		"what too long":            {with(func(f *Finding) { f.What = strings.Repeat("ї", maxText+1) }), "what needs"},
		"one key twice":            {result(good, good), "named twice"},
		"a recheck in round one":   {&Result{Commit: sha, Walked: result().Walked, Rechecks: []Recheck{{Key: "DEMO-1/defect/S1/a", State: RecheckClosed, Evidence: "x"}}}, "no open finding"},
		"more findings than taken": {result(make([]Finding, maxFindings+1)...), "more than 100"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := round().Accept(c.res)
			require.ErrorContains(t, err, c.want)
		})
	}
	longest := with(func(f *Finding) { f.What, f.Issue = strings.Repeat("ї", maxText), strings.Repeat("a", 60) })
	_, err := round().Accept(longest)
	require.NoError(t, err, "exactly at the limits")
}

func TestAccept_LaterRound(t *testing.T) {
	r := round()
	r.After = 1
	open := finding(KindGap, "S1", "sort-order")
	open.Question, open.Proposal = "", "" // of a round from before gaps had them
	open.Key = "DEMO-1/gap/S1/sort-order"
	r.Open = []Finding{open}
	answered := func(state string, fs ...Finding) *Result {
		res := result(fs...)
		res.Rechecks = []Recheck{{Key: open.Key, State: state, Evidence: "the list"}}
		return res
	}
	_, err := r.Accept(result())
	require.ErrorContains(t, err, "was not checked again")
	_, err = r.Accept(answered("fixed"))
	require.ErrorContains(t, err, "open or closed")
	twice := answered(RecheckOpen)
	twice.Rechecks = append(twice.Rechecks, twice.Rechecks[0])
	_, err = r.Accept(twice)
	require.ErrorContains(t, err, "twice")
	_, err = r.Accept(answered(RecheckOpen, finding(KindGap, "S1", "sort-order")))
	require.ErrorContains(t, err, "is open already")
	_, err = r.Accept(answered(RecheckClosed))
	require.ErrorContains(t, err, "the owner has not decided")
	assert.Contains(t, r.Brief(), "The owner has not decided it")
	end, err := r.Accept(answered(RecheckOpen))
	require.NoError(t, err)
	assert.Equal(t, StateFound, end.State, "an undecided gap blocks")

	r.Open[0].Decided = "S2"
	assert.Contains(t, r.Brief(), "The owner decided it: S2.")
	for _, kind := range []string{KindGap, KindBeyond, KindNoise} {
		_, err = r.Accept(answered(RecheckClosed, finding(kind, "S2", "dark-mode")))
		require.ErrorContains(t, err, "looks for regressions", kind)
	}
	end, err = r.Accept(answered(RecheckClosed))
	require.NoError(t, err)
	assert.Equal(t, StatePassed, end.State)
	end, err = r.Accept(answered(RecheckClosed, finding(KindDefect, "S1", "list-is-empty")))
	require.NoError(t, err)
	assert.Equal(t, StateFound, end.State, "a regression")
}

func TestParseProfile(t *testing.T) {
	roles, err := ParseProfile([]byte("roles:\n  - name: owner\n    login: /demo\n  - name: member\n    login: /demo?as=member\n"))
	require.NoError(t, err)
	assert.Equal(t, round().Roles, roles)
	for name, c := range map[string]struct{ body, want string }{
		"empty":        {"", "1 to 10 roles"},
		"no account":   {"roles: [{name: owner, login: /demo}, {name: member}]", "the role member has no account"},
		"twice":        {"roles: [{name: owner, login: /a}, {name: owner, login: /b}]", "twice"},
		"another host": {"roles: [{name: owner, login: 'https://shop.example/login'}]", "a path of the app"},
		"host by //":   {"roles: [{name: owner, login: //shop.example/login}]", "a path of the app"},
		"unknown key":  {"roles: [{name: owner, login: /demo, password: x}]", "cannot be used"},
		"bad name":     {"roles: [{name: 'The Owner', login: /demo}]", "short lower case word"},
		"too large":    {strings.Repeat("#", maxProfile+1), "larger than"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseProfile([]byte(c.body))
			require.ErrorIs(t, err, ErrProfile)
			require.ErrorContains(t, err, c.want)
		})
	}
}
