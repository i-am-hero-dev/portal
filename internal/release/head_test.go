package release

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

// An ok on the head counts when it would count for a release.
func TestJudgeHead(t *testing.T) {
	const head, old = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	minute := func(m int) time.Time { return time.Date(2026, 12, 1, 9, m, 0, 0, time.UTC) }
	ok, back := Verdict{TaskKey: "DEMO-1", SHA: head, OK: true, At: minute(1)}, Verdict{TaskKey: "DEMO-1", SHA: head, At: minute(2)}
	other, void, onOld := ok, ok, ok
	other.TaskKey, void.Unknown, onOld.SHA = "DEMO-2", true, old
	backOnOld := back
	backOnOld.SHA = old
	short := back
	short.SHA = head[:8]
	okShort := ok
	okShort.SHA, okShort.At = head[:39], minute(4)
	later := ok
	later.At = minute(3)
	back.By = taskmodel.Reviewer{ID: "t#codex-1"}
	short.By, later.By = back.By, back.By
	for name, tc := range map[string]struct {
		said []Verdict
		want Reason // "" = nothing holds it
	}{
		"nothing":                 {nil, ReasonNoReview},
		"ok":                      {[]Verdict{ok}, ""},
		"ok of another task":      {[]Verdict{other}, ReasonNoReview},
		"ok that does not count":  {[]Verdict{void}, ReasonNoReview},
		"ok on an earlier commit": {[]Verdict{onOld}, ReasonNoReview},
		"back after ok":           {[]Verdict{ok, back}, ReasonBack},
		"ok after back":           {[]Verdict{back, later}, ""},
		"back, the commit short":  {[]Verdict{ok, short}, ReasonBack},
		"ok, the commit short":    {[]Verdict{okShort}, ReasonNoReview},
		"it lifts no back":        {[]Verdict{back, okShort}, ReasonBack},
		"it hides no earlier ok":  {[]Verdict{ok, okShort}, ""},
		"back on another commit":  {[]Verdict{ok, backOnOld}, ""},
		"back on another, no ok":  {[]Verdict{backOnOld}, ReasonNoReview},
		"back on another, void":   {[]Verdict{void, backOnOld}, ReasonNoReview},
		"the head is back at it":  {[]Verdict{ok, backOnOld, back}, ReasonBack},
	} {
		b := JudgeHead("DEMO-1", head, tc.said)
		if tc.want == "" {
			assert.Nil(t, b, name)
			continue
		}
		if assert.NotNil(t, b, name) {
			assert.Equal(t, tc.want, b.Reason, name)
			assert.NotEmpty(t, b.Detail, name)
		}
	}
}
