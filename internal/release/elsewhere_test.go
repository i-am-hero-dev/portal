package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// inLib is a hand-over of commits that are linked in the project's second repo.
func inLib(minute int, letters ...string) *taskmodel.Comment {
	return inRepo("acme/lib", minute, letters...)
}

func inRepo(repo string, minute int, letters ...string) *taskmodel.Comment {
	c := handOver(minute)
	for _, l := range letters {
		c.Report.Commits = append(c.Report.Commits, taskmodel.CommitRef{SHA: sha(l), URL: "https://github.com/" + repo + "/commit/" + sha(l)})
	}
	return c
}

var ofProject = []string{"acme/app", "acme/lib", "acme/tools"}

func ofA(letter string, ok bool, minute int) Verdict {
	return Verdict{TaskKey: "DEMO-A", SHA: sha(letter), OK: ok, At: at(minute)}
}

// A commit of acme/app was sent back at minute 3, and the fix went to acme/lib.
// Closing the task and releasing the commit go by the same rule.
func TestAnsweredElsewhere(t *testing.T) {
	back, ok := ofA("b", false, 3), func(letter string, minute int) Verdict { return ofA(letter, true, minute) }
	first := handOver(2, sha("b"))
	for name, c := range map[string]struct {
		verdicts  []Verdict
		handOvers []*taskmodel.Comment
		want      bool
	}{
		"the fix got its ok":                                      {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inLib(4, "c")}, true},
		"a fix that was sent back, then another":                  {[]Verdict{back, ofA("c", false, 5), ok("d", 7)}, []*taskmodel.Comment{first, inLib(4, "c"), inLib(6, "d")}, true},
		"the newest first":                                        {[]Verdict{ok("c", 5), back}, []*taskmodel.Comment{inLib(4, "c"), first}, true},
		"the refused commit is named again":                       {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inLib(4, "c"), handOver(6, sha("b"))}, true},
		"no review of the fix":                                    {[]Verdict{back}, []*taskmodel.Comment{first, inLib(4, "c")}, false},
		"the fix was sent back":                                   {[]Verdict{back, ofA("c", false, 5)}, []*taskmodel.Comment{first, inLib(4, "c")}, false},
		"the ok does not count":                                   {[]Verdict{back, unknown(ok("c", 5))}, []*taskmodel.Comment{first, inLib(4, "c")}, false},
		"the ok came before the back":                             {[]Verdict{ok("c", 2), back}, []*taskmodel.Comment{first, inLib(1, "c")}, false},
		"the ok is of work from before the back":                  {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inLib(2, "c")}, false},
		"more work was handed over after the ok":                  {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inLib(4, "c"), inLib(6, "d")}, false},
		"the ok names another commit":                             {[]Verdict{back, ok("d", 5)}, []*taskmodel.Comment{first, inLib(4, "c")}, false},
		"nothing says where the fix is":                           {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, handOver(4, sha("c"))}, false},
		"new work in the first repo beside it":                    {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inLib(4, "c"), handOver(4, sha("e"))}, false},
		"the back names no commit":                                {[]Verdict{{TaskKey: "DEMO-A", At: at(3)}, ok("c", 5)}, []*taskmodel.Comment{first, inLib(4, "c")}, false},
		"no hand-over is known":                                   {[]Verdict{back, ok("c", 5)}, nil, false},
		"new commits, the ok names one":                           {[]Verdict{back, ok("d", 5)}, []*taskmodel.Comment{first, inLib(4, "c", "d")}, true},
		"an old commit is listed again, the ok names it":          {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{inLib(1, "c"), first, inLib(4, "c", "d")}, false},
		"an old commit is listed again, the ok names the new one": {[]Verdict{back, ok("d", 5)}, []*taskmodel.Comment{inLib(1, "c"), first, inLib(4, "c", "d")}, true},
		"a repo that is not the project's":                        {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inRepo("mallory/lib", 4, "c")}, false},
		"a foreign commit beside the fix":                         {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inLib(4, "c"), inRepo("mallory/lib", 4, "d")}, false},
		"the link in capitals":                                    {[]Verdict{back, ok("c", 5)}, []*taskmodel.Comment{first, inRepo("Acme/Lib", 4, "c")}, true},
		"fixes in two other repos, one ok":                        {[]Verdict{back, ok("d", 6)}, []*taskmodel.Comment{first, inLib(4, "c"), inRepo("acme/tools", 5, "d")}, false},
		"fixes in two other repos, both ok":                       {[]Verdict{back, ok("c", 6), ok("d", 7)}, []*taskmodel.Comment{first, inLib(4, "c"), inRepo("acme/tools", 5, "d")}, true},
		"fixes in two other repos, one sent back":                 {[]Verdict{back, ofA("c", false, 6), ok("d", 7)}, []*taskmodel.Comment{first, inLib(4, "c"), inRepo("acme/tools", 5, "d")}, false},
		"then an ok that names no commit":                         {[]Verdict{back, ok("c", 5), {TaskKey: "DEMO-A", OK: true, At: at(6)}}, []*taskmodel.Comment{first, inLib(4, "c")}, true},
		"then an ok on an earlier commit of the first repo":       {[]Verdict{back, ok("c", 5), ok("a", 6)}, []*taskmodel.Comment{first, inLib(4, "c")}, true},
		"only an ok that names no commit":                         {[]Verdict{back, {TaskKey: "DEMO-A", OK: true, At: at(6)}}, []*taskmodel.Comment{first, inLib(4, "c")}, false},
		"the fix was sent back, then an ok that names no commit":  {[]Verdict{back, ofA("c", false, 5), {TaskKey: "DEMO-A", OK: true, At: at(6)}}, []*taskmodel.Comment{first, inLib(4, "c")}, false},
		"the link says another repo, GitHub not so":               {[]Verdict{back, ok("a", 5)}, []*taskmodel.Comment{first, inLib(4, "a")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := &CloseFacts{
				Task: &taskmodel.Task{Key: "DEMO-A", Status: taskmodel.StatusReview}, Verdicts: c.verdicts, HandOvers: c.handOvers, Repos: ofProject,
				Delivery: &deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: sha("a"), At: at(1)}, {Repo: "acme/app", SHA: sha("b"), At: at(2)}}},
			}
			assert.Equal(t, c.want, f.reviewMissing() == "", "close: %s", f.reviewMissing())

			r := &Facts{Line: twoCommits(), Verdicts: c.verdicts}
			for _, key := range r.AskedElsewhere() {
				r.AnswerElsewhere(key, c.handOvers, ofProject)
			}
			assert.Equal(t, c.want, newReviews(r).block(1, 1) == nil, "release")
		})
	}
}

func twoCommits() *model.Line {
	return &model.Line{Repo: "acme/app", Commits: []model.Commit{{SHA: sha("a"), Keys: []string{"DEMO-Z"}}, {SHA: sha("b"), Keys: []string{"DEMO-A"}, Parents: []string{sha("a")}}}}
}

// Newer work in the repo of the back needs its own ok, also when no report names it.
func TestAnsweredElsewhere_NotNewerWork(t *testing.T) {
	verdicts, handOvers := []Verdict{ofA("b", false, 3), ofA("c", true, 5)}, []*taskmodel.Comment{handOver(2, sha("b")), inLib(4, "c")}

	f := &CloseFacts{
		Task: &taskmodel.Task{Key: "DEMO-A", Status: taskmodel.StatusReview}, Verdicts: verdicts, HandOvers: handOvers, Repos: ofProject,
		Delivery: &deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: sha("b"), At: at(2)}, {Repo: "acme/app", SHA: sha("e"), At: at(4)}}},
	}
	assert.Contains(t, f.reviewMissing(), "eeeeeeee has no ok review")

	line := twoCommits()
	line.Commits = append(line.Commits, model.Commit{SHA: sha("e"), Keys: []string{"DEMO-A"}, Parents: []string{sha("b")}})
	r := &Facts{Line: line, Verdicts: verdicts}
	assert.Equal(t, []string{"DEMO-A"}, r.AskedElsewhere())
	r.AnswerElsewhere("DEMO-A", handOvers, ofProject)
	assert.Len(t, r.Verdicts, 2)
	assert.Equal(t, ReasonBack, newReviews(r).block(1, 1).Reason)
}
