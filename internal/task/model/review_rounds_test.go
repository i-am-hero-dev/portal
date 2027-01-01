package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func back(points ...ReviewPoint) *Review {
	return &Review{Verdict: ReviewBack, SHA: bson.NewObjectID().Hex(), Points: points}
}

func at(sha string, r *Review) *Review {
	r.SHA = sha
	return r
}

func TestNewPointRounds(t *testing.T) {
	p := func(what string) ReviewPoint { return ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: what} }
	ok, late := &Review{Verdict: ReviewOK}, back(p("a"))
	late.Late = true
	open := p("said in other words")
	open.Unfixed = true
	for name, c := range map[string]struct {
		reviews []*Review
		want    []int
	}{
		"three with new points":            {[]*Review{back(p("a"), p("b")), back(p("c")), back(p("d"), p("e"), p("f"))}, []int{2, 1, 3}},
		"two are normal":                   {[]*Review{back(p("a")), back(p("b"))}, nil},
		"an ok starts anew":                {[]*Review{back(p("a")), ok, back(p("b")), back(p("c"))}, nil},
		"the last is an ok":                {[]*Review{back(p("a")), back(p("b")), back(p("c")), ok}, nil},
		"a late one decided nothing":       {[]*Review{back(p("a")), back(p("b")), late, back(p("c"))}, []int{1, 1, 1}},
		"the reviewer says it is open":     {[]*Review{back(p("a")), back(p("b")), back(p("c"), open)}, nil},
		"the same words":                   {[]*Review{back(p("a")), back(p("No  test")), back(p("no test"), p("c"))}, nil},
		"open at first, then new ones":     {[]*Review{back(p("a")), back(open), back(p("b")), back(p("c"))}, []int{1, 1, 1}},
		"open at first, one round too few": {[]*Review{back(p("a")), back(open), back(p("b"))}, nil},
		"two on one commit are one round":  {[]*Review{back(p("a")), at("c1", back(p("b"))), at("c1", back(p("c"), p("d")))}, nil},
		"one commit, points together":      {[]*Review{back(p("a")), at("c1", back(p("b"))), at("c1", back(p("c"), p("d"))), back(p("e"))}, []int{1, 3, 1}},
		"another reviewer accepts it":      {[]*Review{back(p("a")), at("c1", back(p("b"))), at("c1", &Review{Verdict: ReviewOK}), back(p("c"))}, []int{1, 1, 1}},
		"an ok, then a back on it":         {[]*Review{back(p("a")), at("c1", &Review{Verdict: ReviewOK}), at("c1", back(p("b"))), back(p("c"))}, []int{1, 1, 1}},
		"the second reviewer says open":    {[]*Review{back(p("a")), at("c1", back(p("b"))), at("c1", back(open)), back(p("c"))}, nil},
		"the second uses the same words":   {[]*Review{back(p("a")), at("c1", back(p("b"))), at("c1", back(p("a"))), back(p("c"))}, nil},
		"an ok on an older commit":         {[]*Review{at("c1", back(p("a"))), at("c2", back(p("b"))), at("c1", &Review{Verdict: ReviewOK}), back(p("c"))}, []int{1, 1, 1}},
		"an ok that does not count":        {[]*Review{back(p("a")), back(p("b")), {Verdict: ReviewOK, ReviewerUnknown: true}, back(p("c"))}, []int{1, 1, 1}},
		"no commit is known":               {[]*Review{at("", back(p("a"))), at("", back(p("b"))), at("", back(p("c")))}, []int{1, 1, 1}},
		"none":                             {nil, nil},
	} {
		assert.Equal(t, c.want, NewPointRounds(c.reviews), name)
	}
}

func TestLastCodexBack(t *testing.T) {
	const codex, claude = "tok#codex-run-1", "tok#0199"
	first, second := back(ReviewPoint{What: "a"}), back(ReviewPoint{What: "b"})
	by := func(who string, r *Review) *Comment { return &Comment{AuthorID: who, Review: r} }
	late, noSHA := back(), back()
	late.Late, noSHA.SHA = true, ""
	merged := by(codex, second)
	merged.MergedFrom = "DEMO-9"
	for name, c := range map[string]struct {
		comments []*Comment
		want     *Review
	}{
		"the newest":                {[]*Comment{by(codex, first), by(codex, second), {AuthorID: codex}}, second},
		"another kind of reviewer":  {[]*Comment{by(codex, first), by(claude, second)}, first},
		"only another kind":         {[]*Comment{by(claude, first)}, nil},
		"an ok after it":            {[]*Comment{by(codex, first), by(codex, &Review{Verdict: ReviewOK})}, nil},
		"a late one":                {[]*Comment{by(codex, first), by(codex, late)}, first},
		"about a merged task":       {[]*Comment{by(codex, first), merged}, first},
		"of an unknown commit":      {[]*Comment{by(codex, first), by(codex, noSHA)}, nil},
		"an open session of Codex":  {[]*Comment{{AuthorID: "tok", AuthorName: "Codex CLI", Review: first}}, first},
		"another accepted the fix":  {[]*Comment{by(codex, first), by(claude, &Review{Verdict: ReviewOK, SHA: "f1"})}, nil},
		"another accepted the same": {[]*Comment{by(codex, first), by(claude, &Review{Verdict: ReviewOK, SHA: first.SHA})}, first},
		"an ok that does not count": {[]*Comment{by(codex, first), by(claude, &Review{Verdict: ReviewOK, ReviewerUnknown: true})}, first},
		"nothing was reviewed here": {nil, nil},
	} {
		assert.Same(t, c.want, LastCodexBack(c.comments), name)
	}
}

func TestLastBack(t *testing.T) {
	const codex, claude = "tok#codex-run-1", "tok#0199"
	by := func(who string, r *Review) *Comment { return &Comment{AuthorID: who, Review: r} }
	sent := func(who, sha string) *Comment { return by(who, at(sha, back())) }
	took := func(who, sha string) *Comment { return by(who, at(sha, &Review{Verdict: ReviewOK})) }
	first, other, noSHA := sent(codex, "c1"), sent(claude, "c1"), sent(codex, "")
	late, merged, deleted, now := sent(claude, "c1"), sent(claude, "c1"), sent(claude, "c1"), time.Now()
	late.Review.Late, merged.MergedFrom, deleted.DeletedAt = true, "DEMO-9", &now
	for name, c := range map[string]struct {
		comments []*Comment
		want     *Comment
	}{
		"of Codex":                      {[]*Comment{first, {}}, first},
		"of another reviewer":           {[]*Comment{other}, other},
		"the newest of both":            {[]*Comment{first, other}, other},
		"of an unknown commit":          {[]*Comment{noSHA}, noSHA},
		"late, merged and deleted ones": {[]*Comment{first, late, merged, deleted}, first},
		"an ok of another commit":       {[]*Comment{first, took(claude, "c2")}, nil},
		"an ok of the same by the same": {[]*Comment{first, took(codex, "c1")}, nil},
		"an ok of the same by another":  {[]*Comment{first, took(claude, "c1")}, first},
		"the other back still stands":   {[]*Comment{other, first, took(codex, "c1")}, other},
		"an ok that does not count":     {[]*Comment{first, by(codex, &Review{Verdict: ReviewOK, SHA: "c2", ReviewerUnknown: true})}, first},
		"a back after the ok":           {[]*Comment{first, took(codex, "c2"), other}, other},
		"nothing was reviewed":          {nil, nil},
	} {
		assert.Same(t, c.want, LastBack(c.comments), name)
	}
}

func TestReviewMarkdown_AnOpenPoint(t *testing.T) {
	r := back(ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: "no test", Unfixed: true}, ReviewPoint{Severity: SeverityNit, What: "a typo"})
	assert.Contains(t, r.Markdown(), "1. [should, repeated] no test\n2. [nit] a typo")
}

func TestAfterBack(t *testing.T) {
	by := func(who string, r *Review) *Comment { return &Comment{AuthorID: who, Review: r} }
	const claude, codex = "tok#0199", "tok#codex-run-1"
	ok, void, late := at("c2", &Review{Verdict: ReviewOK}), at("c2", &Review{Verdict: ReviewOK, ReviewerUnknown: true}), at("c1", back())
	late.Late = true
	merged := by(claude, at("c1", back()))
	merged.MergedFrom = "DEMO-9"
	for name, c := range map[string]struct {
		comments []*Comment
		sha      string
		want     bool
	}{
		"a first review":                     {nil, "c1", false},
		"after a back":                       {[]*Comment{by(claude, at("c1", back())), {}}, "c2", true},
		"no commit is known":                 {[]*Comment{by(claude, at("", back()))}, "", true},
		"after an ok":                        {[]*Comment{by(claude, at("c1", back())), by(claude, ok)}, "c3", false},
		"an ok on this commit":               {[]*Comment{by(claude, at("c1", back())), by(claude, ok)}, "c2", true},
		"an ok, no commit is known":          {[]*Comment{by(claude, at("c1", back())), by(claude, ok)}, "", false},
		"an ok that does not count":          {[]*Comment{by(claude, at("c1", back())), by(claude, void)}, "c3", true},
		"a second look at the same commit":   {[]*Comment{by(claude, at("c1", back()))}, "c1", false},
		"the same, its hash is shorter":      {[]*Comment{by(codex, at("c1", back()))}, "c1a2b3", false},
		"a late back":                        {[]*Comment{by(claude, late)}, "c2", false},
		"of a merged task":                   {[]*Comment{merged}, "c2", false},
		"only an ok on this commit":          {[]*Comment{by(claude, ok)}, "c2", false},
		"the back that a hosted review gets": {[]*Comment{by(codex, at("c1", back())), by(claude, at("c1", &Review{Verdict: ReviewOK}))}, "c2", true},
	} {
		assert.Equal(t, c.want, AfterBack(c.comments, c.sha), name)
	}
}

func TestReviewNormalize_FollowUps(t *testing.T) {
	r := func(p ReviewPoint) *Review {
		return &Review{Verdict: ReviewOK, Summary: "fine", FollowUps: []ReviewPoint{p}, FollowUpTask: "DEMO-5"}
	}
	good := r(ReviewPoint{Severity: " nit ", Where: "a.go:1", What: " a typo ", Fix: "correct it"})
	assert.NoError(t, good.Normalize())
	assert.Equal(t, "a typo", good.FollowUps[0].What)
	assert.Contains(t, good.Markdown(), "Follow-ups in DEMO-5, no reason to send this task back:\n- [nit] a.go:1: a typo → correct it\n")
	assert.ErrorContains(t, r(ReviewPoint{Likelihood: "theoretical", Severity: SeverityBlocker, What: "x", Harm: HarmDataLoss}).Normalize(), "never a follow-up")
	assert.ErrorContains(t, r(ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: "x", Unfixed: true}).Normalize(), "never a follow-up")
	assert.ErrorContains(t, r(ReviewPoint{Severity: SeverityNit}).Normalize(), "follow_up 1: what is required")
	onlyLater := r(ReviewPoint{Severity: SeverityNit, What: "x"})
	onlyLater.Verdict = ReviewBack
	assert.ErrorContains(t, onlyLater.Normalize(), "point", "a follow-up alone is no reason for a back")
}
