package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPRForReview(t *testing.T) {
	sha := func(c string) string { return strings.Repeat(c, 40) }
	d := &Delivery{
		TaskKey: "DEMO-1",
		PRs: []PR{
			{Repo: "acme/app", Number: 1, State: PRMerged, Branch: "hero/DEMO-1", HeadSHA: sha("1")},
			{Repo: "Acme/App", Number: 2, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: sha("b"), OldHeads: []string{sha("8")}},
			{Repo: "acme/app", Number: 3, State: PROpen, Branch: "try/DEMO-1", HeadSHA: sha("c")},
		},
		Branches: []Branch{{Repo: "acme/app", Name: "hero/DEMO-1", LastSHA: sha("b")}, {Repo: "acme/app", Name: "try/DEMO-1", LastSHA: sha("c")}, {Repo: "acme/web", Name: "hero/DEMO-1", LastSHA: sha("e")}},
		Commits: []Commit{
			{Repo: "acme/app", SHA: sha("a")}, {Repo: "acme/app", SHA: sha("b")}, {Repo: "acme/app", SHA: sha("c")},
			{Repo: "acme/app", SHA: sha("d"), OnDefault: true}, {Repo: "acme/web", SHA: sha("f")},
		},
	}
	for name, tc := range map[string]struct {
		sha        string
		pr, passed int
	}{
		"the head":                          {sha("b"), 2, 0},
		"the head, short":                   {sha("b")[:7], 2, 0},
		"an earlier commit":                 {sha("a")[:8], 0, 2},
		"a head that a push replaced":       {sha("8"), 0, 2},
		"the head of another branch":        {sha("c"), 0, 0},
		"a commit of the main branch":       {sha("d"), 0, 0},
		"the head where no request is open": {sha("e"), 0, 0},
		"a repo without an open request":    {sha("f"), 0, 0},
		"a commit nobody told of":           {sha("9"), 0, 0},
	} {
		pr, passed := d.PRForReview(tc.sha)
		number := func(p *PR) int {
			if p == nil {
				return 0
			}
			return p.Number
		}
		assert.Equal(t, []int{tc.pr, tc.passed}, []int{number(pr), number(passed)}, name)
	}
}

// GitHub tells of a push twice, by the push and by the pull request, in any order.
func TestPRForReview_OneOfTheTwoEventsIsMissing(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	record := func() *Delivery {
		d := &Delivery{TaskKey: "DEMO-1"}
		d.SetBranch(Branch{Repo: "acme/app", Name: "hero/DEMO-1", LastSHA: a})
		d.SetPR(&PR{Repo: "Acme/App", Number: 2, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: a})
		return d
	}

	d := record()
	d.SetPR(&PR{Repo: "Acme/App", Number: 2, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: b})
	pr, passed := d.PRForReview(a)
	assert.Nil(t, pr)
	if assert.NotNil(t, passed, "the push of the new head is not read yet") {
		assert.Equal(t, 2, passed.Number)
	}
	pr, _ = d.PRForReview(b)
	assert.NotNil(t, pr)

	d.Commits = []Commit{{Repo: "acme/app", SHA: a, OnDefault: true}}
	pr, passed = d.PRForReview(a)
	assert.Nil(t, pr)
	assert.Nil(t, passed, "the earlier head is on main")
	d.Commits = nil

	d.SetBranch(Branch{Repo: "acme/app", Name: "try/DEMO-1", LastSHA: a})
	d.SetBranch(Branch{Repo: "acme/app", Name: "hero/DEMO-1", LastSHA: b})
	pr, passed = d.PRForReview(a)
	assert.Nil(t, pr)
	assert.Nil(t, passed, "it is the head of another branch")

	d = record()
	d.SetBranch(Branch{Repo: "acme/app", Name: "hero/DEMO-1", LastSHA: b})
	pr, passed = d.PRForReview(b)
	assert.Nil(t, pr)
	assert.Nil(t, passed, "the pull request event of the new head is not read yet")
}

// The one that iamhero can merge is meant, whichever was opened first.
func TestPRForReview_TwoIntoDifferentBranches(t *testing.T) {
	a, old := strings.Repeat("a", 40), strings.Repeat("0", 40)
	into := func(number int, base string) PR {
		return PR{Repo: "acme/app", Number: number, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: a, OldHeads: []string{old}, Base: base}
	}
	for _, prs := range [][]PR{{into(3, "next"), into(4, "")}, {into(4, ""), into(3, "next")}} {
		d := &Delivery{TaskKey: "DEMO-1", PRs: prs}
		pr, _ := d.PRForReview(a)
		assert.Equal(t, 4, pr.Number)
		_, passed := d.PRForReview(old)
		assert.Equal(t, 4, passed.Number)
	}
}
