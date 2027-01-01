package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewestCommitVerdict(t *testing.T) {
	said := func(r Review) *Comment { return &Comment{Review: &r} } //nolint:gocritic // a table
	ok, back := said(Review{Verdict: ReviewOK, SHA: "aaaaaaa"}), said(Review{Verdict: ReviewBack, SHA: "bbbbbbb"})
	taken := said(Review{Verdict: ReviewBack, TakesBack: "aaaaaaa"})
	report := &Comment{Report: &Report{}}
	for name, tc := range map[string]struct {
		in   []*Comment
		want *Comment
	}{
		"nothing said":                        {nil, nil},
		"the newest of two":                   {[]*Comment{ok, back}, back},
		"a report after it":                   {[]*Comment{ok, report}, ok},
		"a late one names no commit":          {[]*Comment{back, said(Review{Verdict: ReviewBack, Late: true})}, back},
		"an ok taken back":                    {[]*Comment{ok, taken}, taken},
		"an ok of nobody known":               {[]*Comment{back, said(Review{Verdict: ReviewOK, SHA: "bbbbbbb", ReviewerUnknown: true})}, back},
		"an ok that is no second opinion":     {[]*Comment{said(Review{Verdict: ReviewOK, SHA: "bbbbbbb", NoSecondOpinion: true})}, nil},
		"a back of nobody known still counts": {[]*Comment{said(Review{Verdict: ReviewBack, SHA: "ccccccc", ReviewerUnknown: true})}, said(Review{Verdict: ReviewBack, SHA: "ccccccc", ReviewerUnknown: true})},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, tc.want, NewestCommitVerdict(tc.in)) })
	}
}

// Whatever stands before and after it, a verdict of the commit itself is found.
func TestOwnVerdict(t *testing.T) {
	said := func(author, verdict, sha string) *Comment {
		return &Comment{AuthorID: "tok#" + author, Review: &Review{Verdict: verdict, SHA: sha}}
	}
	const x = "aaaaaaa1"
	ok, codex, back := said("s1", ReviewOK, "aaaaaaa"), said("codex-1", ReviewOK, x), said("codex-1", ReviewBack, x)
	okElse, backElse := said("codex-1", ReviewOK, "bbbbbbb"), said("codex-1", ReviewBack, "ccccccc")
	taken := &Comment{AuthorID: "tok#s1", Review: &Review{Verdict: ReviewBack, TakesBack: "aaaaaaa1c"}}
	alone, unknown := said("codex-1", ReviewOK, x), said("codex-2", ReviewOK, x)
	alone.Review.NoSecondOpinion, unknown.Review.ReviewerUnknown = true, true
	noCommit := &Comment{Review: &Review{Verdict: ReviewBack, Late: true}}
	for name, tc := range map[string]struct {
		in     []*Comment
		codex  *Comment // for a Codex reviewer
		other  *Comment // for another one
		needed *Comment // for Codex where only its ok counts
	}{
		"nothing said":                {nil, nil, nil, nil},
		"only of other commits":       {[]*Comment{okElse, backElse, noCommit, {Report: &Report{}}}, nil, nil, nil},
		"ok, then a back elsewhere":   {[]*Comment{codex, backElse}, codex, codex, codex},
		"back, then an ok elsewhere":  {[]*Comment{back, okElse}, back, back, back},
		"back, ok and back elsewhere": {[]*Comment{backElse, back, okElse, backElse}, back, back, back},
		"an ok of another model":      {[]*Comment{ok, okElse}, ok, ok, nil},
		"Codex, then another model":   {[]*Comment{codex, ok}, ok, ok, codex},
		"an ok taken back":            {[]*Comment{ok, taken}, taken, taken, taken},
		"of nobody known":             {[]*Comment{unknown}, nil, nil, nil},
		"back, then of nobody known":  {[]*Comment{back, unknown}, back, back, back},
		"no second opinion of Codex":  {[]*Comment{alone}, alone, nil, alone},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Same(t, tc.codex, OwnVerdict(tc.in, x, true, false))
			assert.Same(t, tc.other, OwnVerdict(tc.in, x, false, false))
			assert.Same(t, tc.needed, OwnVerdict(tc.in, x, true, true))
		})
	}
}

// The review that only Codex can give was given up at minute 10.
func TestOwnCodexVerdict(t *testing.T) {
	const x = "aaaaaaa1"
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 3, m, 0, 0, time.UTC) }
	said := func(m int, author, verdict string) *Comment {
		return &Comment{CreatedAt: at(m), AuthorID: "tok#" + author, Review: &Review{Verdict: verdict, SHA: x}}
	}
	unnamed := func(m int, late bool) *Comment {
		return &Comment{CreatedAt: at(m), AuthorID: "tok#s1", Review: &Review{Verdict: ReviewBack, Late: late}}
	}
	for name, tc := range map[string]struct {
		in   []*Comment
		want int // place of the verdict that refuses another review, -1 for none
	}{
		"nothing said":                          {nil, -1},
		"Codex said ok before":                  {[]*Comment{said(9, "codex-1", ReviewOK)}, -1},
		"at that very moment":                   {[]*Comment{said(10, "codex-1", ReviewOK)}, -1},
		"after it":                              {[]*Comment{said(11, "codex-1", ReviewOK)}, 0},
		"after it, then another model":          {[]*Comment{said(11, "codex-1", ReviewOK), said(12, "s1", ReviewOK)}, 0},
		"another model sent it back":            {[]*Comment{said(11, "s1", ReviewBack)}, 0},
		"sent back, then ok of that model":      {[]*Comment{said(11, "s1", ReviewBack), said(12, "s1", ReviewOK)}, -1},
		"sent back, then ok of Codex before":    {[]*Comment{said(8, "s1", ReviewBack), said(9, "codex-1", ReviewOK)}, -1},
		"back of Codex, then ok of another":     {[]*Comment{said(11, "codex-1", ReviewBack), said(12, "s1", ReviewOK)}, -1},
		"ok, then back":                         {[]*Comment{said(11, "codex-1", ReviewOK), said(12, "s1", ReviewBack)}, 1},
		"a back without a commit after it":      {[]*Comment{said(11, "codex-1", ReviewOK), unnamed(12, false)}, -1},
		"the same, then ok of another":          {[]*Comment{said(11, "codex-1", ReviewOK), unnamed(12, false), said(13, "s1", ReviewOK)}, -1},
		"the same, then ok of Codex":            {[]*Comment{said(11, "codex-1", ReviewOK), unnamed(12, false), said(13, "codex-1", ReviewOK)}, 2},
		"a back without a commit before it":     {[]*Comment{unnamed(11, false), said(12, "codex-1", ReviewOK)}, 1},
		"a late one after it":                   {[]*Comment{said(11, "codex-1", ReviewOK), unnamed(12, true)}, 0},
		"sent back, then one without a commit":  {[]*Comment{said(11, "s1", ReviewBack), unnamed(12, false)}, 0},
		"ok of Codex, back, then ok of another": {[]*Comment{said(11, "codex-1", ReviewOK), said(12, "s1", ReviewBack), said(13, "s1", ReviewOK)}, -1},
	} {
		t.Run(name, func(t *testing.T) {
			var want *Comment
			if tc.want >= 0 {
				want = tc.in[tc.want]
			}
			assert.Same(t, want, OwnCodexVerdict(tc.in, x, at(10)))
		})
	}
}
