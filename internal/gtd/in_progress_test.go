package gtd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A task that somebody began and nobody holds any more, such as after a hold, is there to
// be taken like one to do.
func TestAvailable_InProgressWithoutAHolder(t *testing.T) {
	w := &world{}
	p := w.project("", projectmodel.StatusActive)
	w.task(p, "todo")
	begun := func(k *taskmodel.Task) { k.Status = taskmodel.StatusInProgress }
	w.task(p, "left", begun, func(k *taskmodel.Task) {
		k.HeldLog = []taskmodel.HeldChange{{At: now.Add(-time.Hour)}, {At: now, Lifted: true}}
	})
	w.task(p, "held", func(k *taskmodel.Task) { k.Status, k.HeldFrom = taskmodel.StatusHold, taskmodel.StatusInProgress })
	w.task(p, "claimed", begun, func(k *taskmodel.Task) {
		k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: now.Add(time.Hour)}
	})
	assert.ElementsMatch(t, []string{"todo", "left"}, w.keys(Filter{View: ViewAvailable, Unclaimed: true}))
}
