package release_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

func TestProveTag(t *testing.T) {
	at := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		run    string
		after  time.Duration
		proven bool
	}{
		"the check ran":               {model.StepDeployCheck, time.Minute, true},
		"the deploy ran":              {model.StepDeploy, time.Minute, true},
		"it ran for an earlier tag":   {model.StepDeployCheck, -time.Minute, false},
		"another check of the commit": {"tests", time.Minute, false},
	} {
		t.Run(name, func(t *testing.T) {
			steps := []model.Step{
				{Name: c.run, SHA: "abc", Failed: true, At: at.Add(c.after)},
				{Name: model.StepTag, SHA: "abc", Failed: true, Conclusion: "not_tagged", At: at},
			}
			release.ProveTag("acme/app", steps)
			want := model.Step{Name: model.StepTag, SHA: "abc", Failed: true, Conclusion: "not_tagged", At: at}
			if c.proven {
				want.Failed, want.Conclusion, want.URL = false, "success", "https://github.com/acme/app/tree/release/abc"
			}
			assert.Equal(t, want, steps[1])
			assert.True(t, steps[0].Failed, "how the run ended stays")
		})
	}
	release.ProveTag("acme/app", nil)
}
