package model

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Comments of one millisecond are read in the order of their ids, which says nothing.
// The answer is the same for every order.
func TestOKStands_OneMillisecond(t *testing.T) {
	c, x, y := strings.Repeat("c", 40), strings.Repeat("a", 40), strings.Repeat("b", 40)
	const back, ok = ReviewBack, ReviewOK
	late, takesBackC, takesBackX := verdict(back, ""), verdict(back, ""), verdict(back, "")
	takesBackX.Review.TakesBack = x
	late.Review.Late = true
	takesBackC.Review.TakesBack = c
	type ms = []*Comment // the comments of one millisecond
	for name, tc := range map[string]struct {
		moments []ms
		want    bool
	}{
		"a report and the back on its commit, then an ok on older work": {[]ms{{reported(c, y)}, {reported(y, x), verdict(back, x)}, {verdict(ok, x)}, {verdict(ok, c)}}, false},
		"the same, the newer commit is accepted last":                   {[]ms{{reported(c, y)}, {reported(y, x), verdict(back, x)}, {verdict(ok, c)}, {verdict(ok, x)}}, true},
		"an ok and a back":                                 {[]ms{{reported(x)}, {verdict(ok, x), verdict(back, x)}}, false},
		"an ok and a late back":                            {[]ms{{reported(x)}, {verdict(ok, x), late}}, true},
		"an ok and a back that takes back another ok":      {[]ms{{verdict(ok, c)}, {reported(x)}, {verdict(ok, x), takesBackC}}, true},
		"an ok and a report of another commit":             {[]ms{{reported(x)}, {verdict(ok, x), reported(y)}}, false},
		"an ok without a commit and a report":              {[]ms{{reported(x)}, {verdict(ok, ""), reported(y)}}, false},
		"an ok on one of two commits that a report brings": {[]ms{{reported(x, y), verdict(ok, y)}}, false},
		"a report and the ok on its commit":                {[]ms{{reported(c)}, {reported(x), verdict(ok, x)}}, true},
		"two reports, an ok on one":                        {[]ms{{reported(x), reported(y)}, {verdict(ok, y)}}, false},
		"two reports, an ok on each":                       {[]ms{{reported(x), reported(y)}, {verdict(ok, y)}, {verdict(ok, x)}}, true},
		"two reports, an ok on each at once":               {[]ms{{reported(x), reported(y)}, {verdict(ok, y), verdict(ok, x)}}, true},
		"two reports, one ok taken back with the other":    {[]ms{{reported(x), reported(y)}, {verdict(ok, x)}, {verdict(ok, y), takesBackX}}, false},
		"two reports, one ok taken back after the other":   {[]ms{{reported(x), reported(y)}, {verdict(ok, x)}, {verdict(ok, y)}, {takesBackX}}, false},
		"the same, and given again":                        {[]ms{{reported(x), reported(y)}, {verdict(ok, x)}, {verdict(ok, y)}, {takesBackX}, {verdict(ok, x)}}, true},
		"an old ok taken back that nothing needs":          {[]ms{{reported(x)}, {verdict(ok, x)}, {reported(y)}, {verdict(ok, y)}, {takesBackX}}, true},
		"two reports, one ok ended by a back":              {[]ms{{reported(x), reported(y)}, {verdict(ok, y)}, {verdict(back, y)}, {verdict(ok, x)}}, false},
		"the same report twice":                            {[]ms{{reported(x, y), reported(x, y)}, {verdict(ok, y)}}, true},
		"one report names more, an ok on what only it has": {[]ms{{reported(x), reported(x, y)}, {verdict(ok, y)}}, true},
		"one report names more, an ok on what both have":   {[]ms{{reported(x), reported(x, y)}, {verdict(ok, x)}}, false},
		"two reports share a commit, an ok on that one":    {[]ms{{reported(x, y), reported(y, c)}, {verdict(ok, y)}}, false},
		"two reports of the same commit":                   {[]ms{{reported(x), reported(x[:8])}, {verdict(ok, x)}}, true},
	} {
		// Up to two comments share a moment, so these are all orders: a bit turns one moment.
		for turned := range 1 << len(tc.moments) {
			var comments []*Comment
			for i, moment := range tc.moments {
				if moment = slices.Clone(moment); turned&(1<<i) != 0 {
					slices.Reverse(moment)
				}
				for _, said := range moment {
					said.CreatedAt = time.Date(2026, 12, 28, 18, i, 0, 0, time.UTC)
					comments = append(comments, said)
				}
			}
			assert.Equal(t, tc.want, OKStands(comments), "%s, turned: %b", name, turned)
		}
	}
}

// The back came in the millisecond of the ok, and a later ok on other work makes OKStands
// true again: the ok on this commit is ended all the same, in both read orders.
func TestOKAnswers_ABackInTheMillisecondOfTheOK(t *testing.T) {
	a, z := strings.Repeat("a", 40), strings.Repeat("c", 40)
	at := func(minute int, c *Comment) *Comment {
		c.CreatedAt = time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC)
		return c
	}
	first, ok, back, last := at(0, reported(a, z)), at(3, verdict(ReviewOK, a)), at(3, verdict(ReviewBack, a[:8])), at(5, verdict(ReviewOK, z))
	r := &EndedReview{SHA: a, Started: at(1, &Comment{}).CreatedAt, Ended: at(2, &Comment{}).CreatedAt, Beside: func(string) bool { return false }}
	for _, comments := range [][]*Comment{{first, ok, back, last}, {first, back, ok, last}} {
		assert.True(t, OKStands(comments))
		assert.Nil(t, OKAnswers(comments, r))
	}
	assert.Equal(t, ok, OKAnswers([]*Comment{first, ok, last}, r))
}

// The commit that is accepted and the one that was sent back were first named in one
// millisecond: nobody knows which is newer, so the ok does not answer for the task.
func TestOKAnswers_WorkOfOneMillisecond(t *testing.T) {
	a, x, b := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	at := func(minute int, c *Comment) *Comment {
		c.CreatedAt = time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC)
		return c
	}
	r := &EndedReview{SHA: a, Started: at(1, &Comment{}).CreatedAt, Ended: at(2, &Comment{}).CreatedAt, Beside: func(string) bool { return false }}
	first, brought, ok := at(0, reported(a)), at(3, reported(x)), at(5, verdict(ReviewOK, x))
	tied, before := at(3, verdict(ReviewBack, b)), at(1, verdict(ReviewBack, b))
	assert.Nil(t, OKAnswers([]*Comment{first, brought, tied, ok}, r))
	assert.Nil(t, OKAnswers([]*Comment{first, tied, brought, ok}, r))
	assert.Equal(t, ok, OKAnswers([]*Comment{first, before, brought, ok}, r), "the back is on older work")

	// Two reports name the commit that was sent back, one of them the newer one after it.
	old, both, back := at(3, reported(b)), at(3, reported(b, x)), at(4, verdict(ReviewBack, b))
	assert.Equal(t, ok, OKAnswers([]*Comment{first, old, both, back, ok}, r))
	assert.Equal(t, ok, OKAnswers([]*Comment{first, both, old, back, ok}, r))
	turned := at(3, reported(x, b))
	assert.Nil(t, OKAnswers([]*Comment{first, both, turned, back, ok}, r))
	assert.Nil(t, OKAnswers([]*Comment{first, turned, both, back, ok}, r))

	hand := at(3, reported(b))
	hand.Report.State = ReportReadyForReview
	assert.Same(t, hand, HandOverOf([]*Comment{tied, hand}, tied))
	assert.Same(t, hand, HandOverOf([]*Comment{hand, tied}, tied))
}

// An ok and a back of one millisecond: every rule says back, in both read orders.
func TestVerdictRules_OneMillisecond(t *testing.T) {
	const a = "aaaaaaa1aaaaaaa1aaaaaaa1aaaaaaa1aaaaaaa1"
	at := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	ok := &Comment{CreatedAt: at, AuthorID: "t#codex-1", Review: &Review{Verdict: ReviewOK, SHA: a}}
	for name, sha := range map[string]string{"on the commit": a, "without a commit": ""} {
		back := &Comment{CreatedAt: at, Review: &Review{Verdict: ReviewBack, SHA: sha}}
		for _, comments := range [][]*Comment{{ok, back}, {back, ok}} {
			own := back
			if sha == "" {
				own = nil // it is a verdict of no commit
			}
			assert.False(t, OKStandsOn(comments, []string{a}), name)
			assert.Same(t, own, OwnCodexVerdict(comments, a, time.Time{}), name)
			assert.Same(t, own, StandingVerdict(comments, a, true, false), name)
			assert.Same(t, own, StandingVerdict(comments, a, false, false), name)
			last, _, _ := LastVerdict(comments)
			assert.Same(t, back, last, name)
			if sha != "" {
				assert.Same(t, back, NewestCommitVerdict(comments), name)
				assert.Same(t, back, OwnVerdict(comments, a, false, false), name)
			}
		}
	}
}

// Two commits are accepted in one millisecond, and one of the oks is taken back. Every rule
// sees that, whichever ok was read last. An ok on a third commit is no matter of theirs.
func TestTakesBack_OneOfTwoOKs(t *testing.T) {
	a, b, third := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	at := func(minute int, c *Comment) *Comment {
		c.CreatedAt = time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC)
		return c
	}
	okA, okB := at(3, verdict(ReviewOK, a)), at(3, verdict(ReviewOK, b))
	for _, minute := range []int{3, 4} {
		for sha, counts := range map[string]bool{a: true, b: true, third: false} {
			taken := at(minute, verdict(ReviewBack, ""))
			taken.Review.TakesBack = sha
			read := [][]*Comment{{okA, okB, taken}, {okB, okA, taken}}
			if minute == 3 {
				read = append(read, []*Comment{taken, okA, okB}, []*Comment{okB, taken, okA})
			}
			if minute == 4 { // a plain back beside it, and both orders of the two
				plain := at(4, verdict(ReviewBack, sha))
				one, two := CountingVerdicts([]*Comment{okA, okB, plain, taken}), CountingVerdicts([]*Comment{okA, okB, taken, plain})
				assert.Equal(t, one, two)
				assert.Same(t, one[len(one)-1], two[len(two)-1])
			}
			var first *Comment
			for _, comments := range read {
				last, _, _ := LastVerdict(comments)
				assert.Equal(t, counts, last == taken, "minute %d, %s", minute, sha[:1])
				assert.Equal(t, counts, slices.Contains(CountingVerdicts(comments), taken))
				assert.Equal(t, !counts, OKStands(comments))
				if first == nil {
					first = last
				}
				assert.Same(t, first, last, "the same one in every order")
			}
		}
	}
}

// Two retractions of one millisecond, one of an ok that counts now and one of an ok that
// nothing needs any more. Only the first counts, whichever commit sorts first.
func TestTakesBack_AnUnrelatedOneBesideIt(t *testing.T) {
	low, mid, high := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	at := func(minute int, c *Comment) *Comment {
		c.CreatedAt = time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC)
		return c
	}
	takes := func(minute int, sha string) *Comment {
		c := at(minute, verdict(ReviewBack, ""))
		c.Review.TakesBack = sha
		return c
	}
	for _, minute := range []int{3, 4} {
		for _, old := range []string{high, low} {
			now := low
			if old == low {
				now = high
			}
			first, okA, okB := at(1, verdict(ReviewOK, old)), at(3, verdict(ReviewOK, now)), at(3, verdict(ReviewOK, mid))
			counts, unrelated := takes(minute, now), takes(minute, old)
			for _, four := range orders([]*Comment{okA, okB, counts, unrelated}) {
				comments := append([]*Comment{first}, four...)
				slices.SortStableFunc(comments, func(x, y *Comment) int { return x.CreatedAt.Compare(y.CreatedAt) })
				last, sha, _ := LastVerdict(comments)
				assert.Same(t, counts, last, "minute %d, old %s", minute, old[:1])
				assert.Equal(t, now, sha)
				all := CountingVerdicts(comments)
				assert.NotContains(t, all, unrelated)
				assert.Same(t, counts, all[len(all)-1])
				assert.False(t, OKStands(comments))
			}

			// A back without a commit is about the commit reported last, the same one in both orders.
			none, one, two := at(6, verdict(ReviewBack, "")), at(5, reported(low)), at(5, reported(high))
			_, about, _ := LastVerdict([]*Comment{one, two, none})
			_, other, _ := LastVerdict([]*Comment{two, one, none})
			assert.Equal(t, about, other)

			plain := at(5, verdict(ReviewBack, mid))
			beside := takes(5, old)
			for _, two := range orders([]*Comment{plain, beside}) {
				comments := append([]*Comment{at(4, verdict(ReviewOK, now))}, two...)
				last, _, _ := LastVerdict(comments)
				assert.Same(t, plain, last)
				assert.Len(t, CountingVerdicts(comments), 2, "the ok and the plain back")
			}
		}
	}
}

// orders are all orders of the comments.
func orders(comments []*Comment) (all [][]*Comment) {
	if len(comments) < 2 {
		return [][]*Comment{comments}
	}
	for i, c := range comments {
		rest := slices.Delete(slices.Clone(comments), i, i+1)
		for _, o := range orders(rest) {
			all = append(all, append([]*Comment{c}, o...))
		}
	}
	return all
}
