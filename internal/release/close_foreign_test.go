package release

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/taskkey"
)

const foreignRepo = "acme/app"

// merged is a task in review whose commit a went in as m, with an ok at the head a.
func merged(key string) *CloseFacts {
	return &CloseFacts{
		Task: &taskmodel.Task{Key: key, Status: taskmodel.StatusReview},
		Delivery: &deliverymodel.Delivery{
			TaskKey: key,
			Commits: []deliverymodel.Commit{
				{Repo: foreignRepo, SHA: sha("a"), Title: "fix: x (" + key + ")", At: at(1)},
				{Repo: foreignRepo, SHA: sha("d"), Title: key + ": x", OnDefault: true, At: at(3)},
			},
			PRs: []deliverymodel.PR{{Repo: foreignRepo, Number: 1, State: deliverymodel.PRMerged, Branch: "hero/" + key, HeadSHA: sha("a"), MergeSHA: sha("d")}},
		},
		Verdicts: []Verdict{{SHA: sha("a"), OK: true, At: at(2)}},
	}
}

func (f *CloseFacts) told(c deliverymodel.Commit) *CloseFacts { //nolint:gocritic // a test
	c.Repo = foreignRepo
	f.Delivery.Commits = append(f.Delivery.Commits, c)
	return f
}

// The commit names the task only in its body, and was recorded when nothing marked that.
func TestNotClosable_TheWorkOfAnotherTask(t *testing.T) {
	later := deliverymodel.Commit{SHA: sha("b"), Title: "fix: y (DEMO-2)", At: at(5)}
	assert.Empty(t, NotClosable(merged("DEMO-1").told(later)))

	later.OnDefault = true
	assert.Empty(t, NotClosable(merged("DEMO-1").told(later)), "on main")

	f := merged("DEMO-1").told(later)
	f.Verdicts[0].SHA = sha("b")
	assert.Equal(t, []string{"the last commit dddddddd has no ok review"}, NotClosable(f), "an ok on the other's work is none on its own")
}

// The branch of DEMO-2 was made on the one of DEMO-1 and pushed first, so the commit of
// DEMO-1 is on record for both, and the pull request of DEMO-2, which carries it, for
// DEMO-1 too. Whichever goes in first, each task closes on the ok that it had at its own
// head. How a title names its task makes no difference.
func TestNotClosable_StackedBranches(t *testing.T) {
	for _, title := range []string{"fix: x (%s)", "fix(%s): x", "%s: x"} {
		for _, lowerFirst := range []bool{true, false} {
			for _, toldLate := range []bool{true, false} {
				lower, upper := stacked(title, lowerFirst, toldLate)
				name := fmt.Sprintf("%s, the lower one first: %t, its commit told late: %t", title, lowerFirst, toldLate)
				assert.Empty(t, NotClosable(lower), "DEMO-1: "+name)
				assert.Empty(t, NotClosable(upper), "DEMO-2: "+name)

				upper.Verdicts[0].SHA = sha("a")
				assert.Equal(t, []string{"the last commit eeeeeeee has no ok review"}, NotClosable(upper), "an ok on the lower one's work: "+name)
				lower.Verdicts = nil
				assert.NotEmpty(t, NotClosable(lower), "without its own ok: "+name)
			}
		}
	}
}

// stacked is DEMO-1 with the head a, merged as d, and DEMO-2 on top of it with the head
// b, merged as e.
func stacked(title string, lowerFirst, toldLate bool) (lower, upper *CloseFacts) {
	dAt, eAt := at(5), at(6)
	if !lowerFirst {
		dAt, eAt = eAt, dAt
	}
	of := func(key string) string { return fmt.Sprintf(title, key) }
	a := deliverymodel.Commit{Repo: foreignRepo, SHA: sha("a"), Title: of("DEMO-1"), At: at(1)}
	b := deliverymodel.Commit{Repo: foreignRepo, SHA: sha("b"), Title: of("DEMO-2"), At: at(2)}
	prA := deliverymodel.PR{Repo: foreignRepo, Number: 1, Title: of("DEMO-1"), State: deliverymodel.PRMerged, Branch: "hero/DEMO-1", HeadSHA: a.SHA, MergeSHA: sha("d"), At: dAt}
	prB := deliverymodel.PR{Repo: foreignRepo, Number: 2, Title: of("DEMO-2"), State: deliverymodel.PRMerged, Branch: "hero/DEMO-2", HeadSHA: b.SHA, MergeSHA: sha("e"), At: eAt}

	record := func(key, ok string) *CloseFacts {
		return &CloseFacts{
			Task: &taskmodel.Task{Key: key, Status: taskmodel.StatusReview}, Delivery: &deliverymodel.Delivery{TaskKey: key},
			Verdicts: []Verdict{{SHA: ok, OK: true, At: at(3)}},
		}
	}
	lower, upper = record("DEMO-1", a.SHA), record("DEMO-2", b.SHA)
	lower.Delivery.AddCommit(&a)
	if toldLate { // the push that brought a is told after the merges
		a.At = at(9)
	} else {
		upper.Delivery.AddCommit(&a)
	}
	upper.Delivery.AddCommit(&b)
	mergeA := func() { lower.Delivery.MergePR(&prA) }
	mergeB := func() {
		if slices.Contains(taskkey.OfWork(a.Title, "DEMO"), "DEMO-1") { // what ties a pull request to the task of a commit in it
			lower.Delivery.TieWork(&prB, a.SHA)
			lower.Delivery.MergePR(&prB)
		}
		upper.Delivery.MergePR(&prB)
	}
	if lowerFirst {
		mergeA()
		mergeB()
	} else {
		mergeB()
		mergeA()
	}
	upper.Delivery.AddCommit(&a)
	return lower, upper
}

func TestNotClosable_OwnWorkWithAnotherKey(t *testing.T) {
	other := deliverymodel.Commit{SHA: sha("b"), Title: "fix: y (DEMO-2)", At: at(5)}
	for name, own := range map[string]func(*CloseFacts){
		"the head of its pull request": func(f *CloseFacts) {
			f.Delivery.PRs = append(f.Delivery.PRs, deliverymodel.PR{Repo: foreignRepo, Number: 2, State: deliverymodel.PRClosed, Branch: "hero/DEMO-1", HeadSHA: sha("b")})
		},
		"the head of its branch": func(f *CloseFacts) {
			f.Delivery.Branches = []deliverymodel.Branch{{Repo: foreignRepo, Name: "hero/DEMO-1", LastSHA: sha("b")}}
		},
		"the merge that carried its work": func(f *CloseFacts) {
			f.Delivery.PRs = append(f.Delivery.PRs, deliverymodel.PR{Repo: foreignRepo, Number: 2, State: deliverymodel.PRMerged, Branch: "hero/DEMO-2", Work: sha("c"), HeadSHA: sha("e"), MergeSHA: sha("b")})
		},
		"it landed a pull request that went into another branch": func(f *CloseFacts) {
			f.Delivery.PRs = append(f.Delivery.PRs, deliverymodel.PR{Repo: foreignRepo, Number: 2, State: deliverymodel.PRMerged, Branch: "hero/DEMO-1", Base: "hero/DEMO-2", HeadSHA: sha("e"), MergeSHA: sha("c"), LandedSHA: sha("b")})
		},
		"the hand-over names it": func(f *CloseFacts) { f.HandOver = handOver(1, sha("b")) },
	} {
		f := merged("DEMO-1").told(other)
		own(f)
		assert.Equal(t, []string{"the last commit bbbbbbbb has no ok review"}, NotClosable(f), name)
	}
	f := merged("DEMO-1").told(other)
	f.Delivery.Branches = []deliverymodel.Branch{{Repo: foreignRepo, Name: "hero/DEMO-12", LastSHA: sha("b")}}
	assert.Empty(t, NotClosable(f), "the branch of a task whose key only begins the same")

	for name, pr := range map[string]deliverymodel.PR{
		"a fork":             {Branch: "hero/DEMO-1", Fork: true},
		"the other's branch": {Branch: "hero/DEMO-2"},
	} {
		pr.Repo, pr.Number, pr.State, pr.HeadSHA = foreignRepo, 2, deliverymodel.PRClosed, sha("b")
		f = merged("DEMO-1").told(other)
		f.Delivery.PRs = append(f.Delivery.PRs, pr)
		assert.Empty(t, NotClosable(f), name)
	}
}

func TestNotClosable_TheKeyInTheTitle(t *testing.T) {
	for title, foreign := range map[string]bool{
		"fix: y (DEMO-2)":          true,
		"fix: y (DEMO-12)":         true,
		"fix: y (demo-2)":          true,
		"fix: y (DEMO-2, DEMO-3)":  true,
		"fix: y (DEMO-1)":          false,
		"fix: y (demo-1)":          false,
		"fix: y (DEMO-2, DEMO-1)":  false,
		"fix: y (DEMO-2) (DEMO-1)": false,
		"fix: y (DEMO-2) (#7)":     true, // a squash of a pull request that is not on record
		"fix: y (DEMO-2 at 15:35)": false,
		"fix: what DEMO-2 broke":   false,
		"DEMO-2: y":                true,
		"DEMO-2, DEMO-3: y":        true,
		"[DEMO-2] y":               true,
		"fix(DEMO-2): y":           true,
		"fix(DEMO-2)!: y":          true,
		"fix(DEMO-2): y (#7)":      true,
		"DEMO-1: after DEMO-2":     false,
		"DEMO-2, DEMO-1: y":        false,
		"fix(DEMO-2): y (DEMO-1)":  false,
		"fix(DEMO-1): y":           false,
		"fix: y (OTHER-2)":         false,
		"fix: y":                   false,
		"":                         false,
	} {
		f := merged("DEMO-1").told(deliverymodel.Commit{SHA: sha("b"), Title: title, At: at(5)})
		assert.Equal(t, foreign, len(NotClosable(f)) == 0, "%q", title)
	}
}
