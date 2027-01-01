package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

func TestStartRunner(t *testing.T) {
	now := utc.Now()
	mk := func(change func(*model.Runner)) *model.Runner {
		r := &model.Runner{Name: "studio", Host: "Studio.local", LastSeenAt: &now, Status: model.Status{Modes: []string{model.ModeHandsOn}, StartFolder: true}}
		change(r)
		return r
	}
	same := func(*model.Runner) {}
	for name, c := range map[string]struct {
		active []*model.Runner
		want   string
	}{
		"online":           {[]*model.Runner{mk(same)}, ""},
		"own computer":     {[]*model.Runner{mk(func(r *model.Runner) { r.Seats = []string{"u2", "u1"} })}, ""},
		"another computer": {[]*model.Runner{mk(func(r *model.Runner) { r.Name, r.Host = "laptop", "laptop" })}, "no runner is online on Studio"},
		"offline": {[]*model.Runner{mk(func(r *model.Runner) {
			old := now.Add(-time.Hour)
			r.LastSeenAt = &old
		})}, "no runner is online on Studio"},
		"two with one name":    {[]*model.Runner{mk(same), mk(same)}, "several computers"},
		"no herdr, no hosting": {[]*model.Runner{mk(func(r *model.Runner) { r.Status.Modes = []string{model.ModeTest, model.ModeAuto} })}, "has no herdr and does not host sessions"},
		"no herdr, hosts sessions": {[]*model.Runner{mk(func(r *model.Runner) {
			r.Status = model.Status{Modes: []string{model.ModeAuto}, Pipelines: []string{model.SessionPipeline}, StartFolder: true, StartHosted: true}
		})}, ""},
		"no herdr, hosts sessions, old": {[]*model.Runner{mk(func(r *model.Runner) {
			r.Status = model.Status{Modes: []string{model.ModeAuto}, Pipelines: []string{model.SessionPipeline}, StartFolder: true}
		})}, "too old"},
		"old runner":      {[]*model.Runner{mk(func(r *model.Runner) { r.Status.StartFolder = false })}, "too old"},
		"somebody else's": {[]*model.Runner{mk(func(r *model.Runner) { r.Seats = []string{"u2"} })}, "another member's computer"},
	} {
		t.Run(name, func(t *testing.T) {
			rn, err := startRunner(c.active, &runner.ScheduledStartInput{Machine: "Studio", Person: "u1"}, now)
			if c.want == "" {
				require.NoError(t, err)
				assert.Equal(t, "studio", rn.Name)
				return
			}
			require.ErrorContains(t, err, c.want)
			assert.True(t, isRefusal(err), "the message says why, nothing is retried")
		})
	}
}
