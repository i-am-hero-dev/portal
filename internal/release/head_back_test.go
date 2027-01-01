package release

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

// A later ok takes a back of the head away only from its reviewer or from a person.
func TestJudgeHead_AStandingBack(t *testing.T) {
	const head = "1111111111111111111111111111111111111111"
	minute := func(m int) time.Time { return time.Date(2026, 12, 1, 9, m, 0, 0, time.UTC) }
	a, b := taskmodel.Reviewer{ID: "t#codex-1"}, taskmodel.Reviewer{ID: "t#codex-2"}
	hosted, person := taskmodel.Reviewer{}, taskmodel.Reviewer{Person: true}
	back := func(by taskmodel.Reviewer, m int) Verdict {
		return Verdict{TaskKey: "DEMO-1", SHA: head, By: by, At: minute(m)}
	}
	ok := func(by taskmodel.Reviewer, m int) Verdict {
		v := back(by, m)
		v.OK = true
		return v
	}
	took := back(a, 2)
	took.SHA, took.TakesBack = "", head[:8]
	for name, tc := range map[string]struct {
		said  []Verdict
		holds bool
	}{
		"ok of another reviewer":       {[]Verdict{back(a, 1), ok(b, 2)}, true},
		"ok of the same":               {[]Verdict{back(a, 1), ok(a, 2)}, false},
		"ok of a person":               {[]Verdict{back(a, 1), ok(person, 2)}, false},
		"a person's back, ok of agent": {[]Verdict{back(person, 1), ok(a, 2)}, true},
		"two hosted runs":              {[]Verdict{back(hosted, 1), ok(hosted, 2)}, true},
		"hosted ok after a session":    {[]Verdict{back(a, 1), ok(hosted, 2)}, true},
		"two oks":                      {[]Verdict{ok(a, 1), ok(b, 2)}, false},
		"one of two backs is answered": {[]Verdict{back(a, 1), back(b, 2), ok(b, 3)}, true},
		"both are answered":            {[]Verdict{back(a, 1), back(b, 2), ok(a, 3), ok(b, 4)}, false},
		"the same moment":              {[]Verdict{back(a, 1), ok(b, 1)}, true},
		"an ok taken back":             {[]Verdict{ok(a, 1), took, ok(b, 3)}, true},
	} {
		got := JudgeHead("DEMO-1", head, tc.said)
		if !tc.holds {
			assert.Nil(t, got, name)
			continue
		}
		if assert.NotNil(t, got, name) {
			assert.Equal(t, ReasonBack, got.Reason, name)
		}
	}
	named := JudgeHead("DEMO-1", head, []Verdict{back(a, 1), ok(b, 2)})
	assert.Contains(t, named.Detail, "sent this commit back at 2026-12-01 09:01 UTC (session codex-1)")
	of := JudgeHead("DEMO-1", head, []Verdict{back(person, 1), ok(b, 2)})
	assert.Contains(t, of.Detail, "(a person)")
}
