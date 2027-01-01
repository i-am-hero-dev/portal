package release

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/release/model"
)

func TestUntested(t *testing.T) {
	asked := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	check := func(name, status, conclusion string) model.Check {
		return model.Check{Name: name, Status: status, Conclusion: conclusion}
	}
	for name, tc := range map[string]struct {
		have   []model.Check
		change func(l *model.Line, c *model.Commit)
		want   bool
	}{
		"nothing ran":                 {want: true},
		"one passed, one did not run": {have: []model.Check{check("lint", "completed", "success")}, want: true},
		"cancelled":                   {have: []model.Check{check("tests", "completed", "cancelled")}, want: true},
		"one runs":                    {have: []model.Check{check("lint", "queued", "")}},
		"one failed":                  {have: []model.Check{check("lint", "completed", "timed_out")}},
		"all passed":                  {have: []model.Check{check("lint", "completed", "success"), check("tests", "completed", "success")}},
		"not read":                    {change: func(_ *model.Line, c *model.Commit) { c.ChecksRead = false }},
		"a check finished since":      {change: func(l *model.Line, c *model.Commit) { l.CheckNotes = []model.CheckNote{{SHA: c.SHA, At: asked}} }},
		"another check is required":   {change: func(l *model.Line, _ *model.Commit) { l.ChecksAddedAt = asked }},
	} {
		t.Run(name, func(t *testing.T) {
			c := &model.Commit{SHA: "a", ChecksRead: true, ChecksAt: asked, Checks: tc.have}
			l := &model.Line{Checks: []string{"lint", "tests"}}
			if tc.change != nil {
				tc.change(l, c)
			}
			got := Untested(&State{Line: l, Answer: Answer{Checks: &Block{Commit: c}}})
			assert.Equal(t, tc.want, got != nil)
		})
	}
	assert.Nil(t, Untested(&State{}))
	assert.Nil(t, Untested(&State{Line: &model.Line{}}), "no commit waits for its checks")
}

func TestOnlyPart(t *testing.T) {
	st := &State{Line: &model.Line{Checks: []string{"tests", "every-test"}}}
	check := func(name, conclusion string) model.Check {
		return model.Check{Name: name, Status: "completed", Conclusion: conclusion}
	}
	for name, tc := range map[string]struct {
		have []model.Check
		want bool
	}{
		"after a push":                    {have: []model.Check{check("tests", "success"), check("every-test", "skipped")}, want: true},
		"the nightly run was here too":    {have: []model.Check{check("tests", "success"), check("every-test", "skipped"), check("every-test", "success")}},
		"a stopped nightly run after it":  {have: []model.Check{check("every-test", "skipped"), check("every-test", "cancelled")}, want: true},
		"a stopped nightly run before it": {have: []model.Check{check("every-test", "cancelled"), check("every-test", "skipped")}, want: true},
		"it did not run":                  {have: []model.Check{check("tests", "success")}},
		"thrown out":                      {have: []model.Check{check("tests", "cancelled"), check("every-test", "cancelled")}},
		"another check, not required too": {have: []model.Check{check("tests", "success"), check("browser", "skipped")}},
	} {
		assert.Equal(t, tc.want, OnlyPart(st, &model.Commit{Checks: tc.have}), name)
	}
}

func TestMayStartTests(t *testing.T) {
	for name, tc := range map[string]struct {
		runs []TestRun
		want bool
	}{
		"never ran":                        {want: true},
		"thrown out by a newer push":       {runs: []TestRun{{SHA: "a", Status: "completed", Conclusion: "cancelled"}}, want: true},
		"waits in the queue":               {runs: []TestRun{{SHA: "a", Status: "pending"}}},
		"runs":                             {runs: []TestRun{{SHA: "a", Status: "in_progress"}}},
		"thrown out, and runs again":       {runs: []TestRun{{SHA: "a", Status: "completed", Conclusion: "cancelled"}, {SHA: "a", Status: "queued"}}},
		"failed":                           {runs: []TestRun{{SHA: "a", Status: "completed", Conclusion: "failure"}}},
		"passed, so another check lacks":   {runs: []TestRun{{SHA: "a", Status: "completed", Conclusion: "success"}}},
		"was dispatched and cancelled":     {runs: []TestRun{{SHA: "a", Dispatched: true, Status: "completed", Conclusion: "cancelled"}}},
		"another push runs":                {runs: []TestRun{{SHA: "b", Status: "in_progress"}}, want: true},
		"another dispatched run waits":     {runs: []TestRun{{SHA: "b", Dispatched: true, Status: "queued"}}},
		"another dispatched run has ended": {runs: []TestRun{{SHA: "b", Dispatched: true, Status: "completed", Conclusion: "failure"}}, want: true},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, tc.want, MayStartTests(tc.runs, "a")) })
	}
}

func TestMayStartAllTests(t *testing.T) {
	asked := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	push := func(status, conclusion string) TestRun {
		return TestRun{SHA: "a", Status: status, Conclusion: conclusion, EndedAt: asked.Add(time.Hour)}
	}
	night := func(status, conclusion string, ended time.Duration) TestRun {
		return TestRun{SHA: "a", Nightly: true, Status: status, Conclusion: conclusion, EndedAt: asked.Add(ended)}
	}
	hand := func(status, conclusion string, ended time.Duration) TestRun {
		return TestRun{SHA: "a", Dispatched: true, Status: status, Conclusion: conclusion, EndedAt: asked.Add(ended)}
	}
	for name, tc := range map[string]struct {
		run  TestRun
		want bool
	}{
		"the push passed":                               {push("completed", "success"), true},
		"another job of the push runs":                  {push("in_progress", ""), true},
		"another job of the push failed":                {push("completed", "failure"), true},
		"the nightly run waits":                         {night("pending", "", 0), false},
		"the nightly run works":                         {night("in_progress", "", 0), false},
		"the nightly run was stopped":                   {night("completed", "cancelled", -time.Second), true},
		"its other job failed, not in the checks":       {night("completed", "failure", time.Second), false},
		"it failed, and the checks are later":           {night("completed", "failure", -time.Second), true},
		"the nightly run passed, not in the checks":     {night("completed", "success", time.Second), false},
		"it passed as the checks were asked for":        {night("completed", "success", 0), false},
		"it passed, and the checks are later":           {night("completed", "success", -time.Second), true},
		"nightly at another commit":                     {TestRun{SHA: "b", Nightly: true, Status: "in_progress"}, true},
		"a run by hand works":                           {hand("in_progress", "", 0), false},
		"all by hand passed, not in the checks":         {hand("completed", "success", time.Second), false},
		"one test by hand passed, the checks are later": {hand("completed", "success", -time.Second), true},
		"a run by hand failed":                          {hand("completed", "failure", -time.Second), false},
		"a run by hand was stopped":                     {hand("completed", "cancelled", -time.Second), false},
		"by hand at another commit waits":               {TestRun{SHA: "b", Dispatched: true, Status: "queued"}, false},
		"by hand at another commit ended":               {TestRun{SHA: "b", Dispatched: true, Status: "completed", Conclusion: "failure"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, MayStartAllTests([]TestRun{push("completed", "success"), tc.run}, "a", asked))
		})
	}
}

func TestTestsBegan(t *testing.T) {
	assert.True(t, TestsBegan([]TestRun{{SHA: "a", Ref: "main"}, {SHA: "a", Ref: "ci/a", Dispatched: true}}, "a"))
	for name, run := range map[string]TestRun{
		"of a push":         {SHA: "a", Ref: "ci/a"},
		"started by a hand": {SHA: "a", Ref: "ci/by-hand", Dispatched: true},
		"of another commit": {SHA: "b", Ref: "ci/b", Dispatched: true},
	} {
		assert.False(t, TestsBegan([]TestRun{run}, "a"), name)
	}
}
