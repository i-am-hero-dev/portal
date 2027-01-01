package service

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A second reviewer with only a should does not hide the blocker of the first.
func TestLimitQuestion_EveryReviewerOfTheWork(t *testing.T) {
	report := bson.NewObjectID()
	for name, work := range map[string]taskmodel.Review{"a commit": {SHA: "aaaaaaaa1"}, "a report": {Report: report}} {
		t.Run(name, func(t *testing.T) {
			back := func(severity, what, filed string) *taskmodel.Comment {
				r := work
				r.Verdict, r.FollowUpTask = taskmodel.ReviewBack, filed
				r.Points = []taskmodel.ReviewPoint{{Severity: severity, What: what, Unfixed: severity == "blocker"}}
				return &taskmodel.Comment{ID: bson.NewObjectID(), Review: &r}
			}
			covered := back("should", "covered", "")
			covered.Review.FollowUps = []taskmodel.ReviewPoint{{Destination: "DEMO-3"}}
			comments := []*taskmodel.Comment{covered, back("should", "first", ""), back("blocker", "loses data", "DEMO-2"), back("should", "naming", "")}

			got := limitQuestion(&taskmodel.Task{}, comments, comments, utc.Now())
			assert.Regexp(t, "- \\[blocker\\] loses data [^\n]*\n- \\[should\\] covered [^\n]*\n- \\[should\\] first [^\n]*\n- \\[should\\] naming ", got)
			assert.Contains(t, got, "filed in DEMO-3, DEMO-2 already")
			assert.Contains(t, got, "Recommended: keep going")
			assert.NotContains(t, got, "at commit .")
		})
	}
}

// limitBacks are n backs of one day, each on a new commit with a new scenario; the newest
// has the point last.
func limitBacks(n int, last taskmodel.ReviewPoint) []*taskmodel.Comment {
	out := make([]*taskmodel.Comment, n)
	for i := range out {
		p := taskmodel.ReviewPoint{Severity: taskmodel.SeverityBlocker, What: fmt.Sprint("case ", i), Scenario: fmt.Sprint("@test case ", i)}
		if i == n-1 {
			last.Scenario = p.Scenario
			p = last
		}
		out[i] = &taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: fmt.Sprint("aaaaaaa", i), Points: []taskmodel.ReviewPoint{p}}}
	}
	return out
}

func TestLimitQuestion_Recommendation(t *testing.T) {
	blocker := func(likelihood string, unfixed bool, harm string) taskmodel.ReviewPoint {
		return taskmodel.ReviewPoint{Severity: taskmodel.SeverityBlocker, What: "another alias", Likelihood: likelihood, Unfixed: unfixed, Harm: harm}
	}
	regression := func(likelihood string, unfixed bool) taskmodel.ReviewPoint {
		p := blocker(likelihood, unfixed, "")
		p.What = taskmodel.RegressionLabel + " " + p.What
		return p
	}
	for name, c := range map[string]struct {
		backs int
		last  taskmodel.ReviewPoint
		want  string
	}{
		"new and theoretical":     {5, blocker(taskmodel.LikelyTheoretical, false, ""), "accept with follow-ups"},
		"new and likely":          {4, blocker(taskmodel.LikelyNow, false, ""), "accept with follow-ups"},
		"unfixed and theoretical": {4, blocker(taskmodel.LikelyTheoretical, true, ""), "accept with follow-ups"},
		"unfixed and likely now":  {4, blocker(taskmodel.LikelyNow, true, ""), "keep going"},
		"unfixed and sometimes":   {4, blocker(taskmodel.LikelySometimes, true, ""), "keep going"},
		"unfixed and not rated":   {4, blocker("", true, ""), "keep going"},
		"new but loses data":      {5, blocker(taskmodel.LikelyTheoretical, false, taskmodel.HarmDataLoss), "accept with follow-ups"},
		"theoretical loses data":  {4, blocker(taskmodel.LikelyTheoretical, true, taskmodel.HarmDataLoss), "accept with follow-ups"},
		"a new regression":        {5, regression(taskmodel.LikelyTheoretical, false), "accept with follow-ups"},
		"an unfixed regression":   {4, regression(taskmodel.LikelyNow, true), "keep going"},
	} {
		backs := limitBacks(c.backs, c.last)
		got := limitQuestion(&taskmodel.Task{}, backs, backs, utc.Now())
		assert.Contains(t, got, "Recommended: "+c.want, name)
		assert.Contains(t, got, "another alias (likelihood: ", name)
	}
}

// Two reviewers of one commit name the point; only the second says it was never fixed.
func TestLimitQuestion_ALaterCopySaysUnfixed(t *testing.T) {
	first := taskmodel.ReviewPoint{Severity: taskmodel.SeverityBlocker, What: "lost write", Likelihood: taskmodel.LikelyTheoretical}
	again := first
	again.Unfixed, again.Likelihood = true, taskmodel.LikelyNow
	backs := limitBacks(4, first)
	copyOf := *backs[3].Review
	copyOf.Points = []taskmodel.ReviewPoint{again}
	backs = append(backs, &taskmodel.Comment{ID: bson.NewObjectID(), Review: &copyOf})

	got := limitQuestion(&taskmodel.Task{}, backs, backs, utc.Now())
	assert.Contains(t, got, "lost write (likelihood: now; unfixed from an earlier round)")
	assert.Contains(t, got, "Recommended: keep going")
}

// The reviewer of the newest commit was not told of the first back, and marks nothing.
func TestLimitQuestion_NamedByAnEarlierBack(t *testing.T) {
	p := taskmodel.ReviewPoint{Severity: taskmodel.SeverityBlocker, What: "lost write", Likelihood: taskmodel.LikelyNow}
	backs := limitBacks(4, p)
	backs[0].Review.Points = []taskmodel.ReviewPoint{p}

	got := limitQuestion(&taskmodel.Task{}, backs, backs, utc.Now())
	assert.Contains(t, got, "lost write (likelihood: now; unfixed from an earlier round)")
	assert.Contains(t, got, "Recommended: keep going")
}
