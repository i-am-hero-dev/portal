package testtrain

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

func TestNoTaker(t *testing.T) {
	now := utc.Now()
	seen := func(name string, tests bool, ago time.Duration) *model.Runner {
		at := now.Add(-ago)
		return &model.Runner{Name: name, LastSeenAt: &at, Status: model.Status{TestJobs: tests}}
	}
	never := &model.Runner{Name: "new", Status: model.Status{TestJobs: true}}
	silent := "no computer that runs test jobs has answered for 16 hours, the last one was laptop"
	heldFor := func(by string, d, ago time.Duration) *model.Runner {
		m, since := seen("mini", true, ago), now.Add(-d)
		m.Status.TestsHeld, m.Status.TestsHeldSince = by, &since
		return m
	}
	long := heldAfter + time.Millisecond
	for name, c := range map[string]struct {
		machines []*model.Runner
		want     string
	}{
		"no machine":                   {nil, noTaker},
		"none is allowed to":           {[]*model.Runner{seen("laptop", false, 0)}, noTaker},
		"never answered":               {[]*model.Runner{never}, noTaker},
		"it answers":                   {[]*model.Runner{seen("laptop", true, time.Minute)}, ""},
		"closed for the night":         {[]*model.Runner{seen("laptop", true, 15*time.Hour)}, ""},
		"exactly the limit":            {[]*model.Runner{seen("laptop", true, goneAfter)}, ""},
		"just over the limit":          {[]*model.Runner{seen("laptop", true, goneAfter+time.Millisecond)}, silent},
		"another one answers":          {[]*model.Runner{seen("laptop", true, 2*goneAfter), seen("gpu-box", true, 0)}, ""},
		"the one that answers may not": {[]*model.Runner{seen("gpu-box", false, 0), seen("laptop", true, 2*goneAfter)}, silent},
		"the last of several":          {[]*model.Runner{seen("gpu-box", true, 9*goneAfter), seen("laptop", true, 2*goneAfter), never, seen("old", true, 5*goneAfter)}, silent},
		"its disk is full":             {[]*model.Runner{heldFor(model.HeldByDisk, long, 0)}, "no test job was taken for 2 hours, the disk of the computer is full: mini"},
		"a job cannot be stopped":      {[]*model.Runner{heldFor(model.HeldByJob, long, 0)}, "no test job was taken for 2 hours, an earlier one cannot be stopped on the computer: mini"},
		"it waits for a restart":       {[]*model.Runner{heldFor(model.HeldByRestart, long, 0)}, "no test job was taken for 2 hours, the iamhero runner waits for a restart on the computer: mini"},
		"another reason":               {[]*model.Runner{heldFor("other", long, 0)}, "no test job was taken for 2 hours, the computer holds them back: mini"},
		"held exactly the limit":       {[]*model.Runner{heldFor(model.HeldByDisk, heldAfter, 0)}, ""},
		"held, then asleep":            {[]*model.Runner{heldFor(model.HeldByDisk, 10*time.Hour, 9*time.Hour)}, ""},
		"held, another one takes jobs": {[]*model.Runner{heldFor(model.HeldByDisk, long, 0), seen("gpu-box", true, time.Minute)}, ""},
		"held, another one is asleep":  {[]*model.Runner{heldFor(model.HeldByDisk, long, 0), seen("laptop", true, 10*time.Hour)}, ""},
		"held, another one is gone":    {[]*model.Runner{seen("laptop", true, 2*goneAfter), heldFor(model.HeldByDisk, long, 0)}, "no test job was taken for 2 hours, the disk of the computer is full: mini"},
		"held, then switched off":      {[]*model.Runner{heldFor(model.HeldByDisk, 3*goneAfter, 2*goneAfter)}, "no computer that runs test jobs has answered for 16 hours, the last one was mini"},
	} {
		assert.Equal(t, c.want, NoTaker(c.machines, now), name)
	}
	cut := NoTaker([]*model.Runner{seen(strings.Repeat("n", 200), true, 2*goneAfter)}, now)
	assert.Contains(t, code(cut), "for 16 hours", "a long name does not push it out of the comment")
}
