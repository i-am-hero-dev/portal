package apps

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/reaction"
	runnersvc "iamhero.dev/internal/runner/service"
)

// Without them the verdict of a hosted review of a report is refused after its run was paid for.
func TestWirePicked(t *testing.T) {
	o := &reaction.SecondOpinion{}
	wirePicked(o, &runnersvc.CommitReviews{})
	assert.NotNil(t, o.Picked)
	assert.NotNil(t, o.PickedCodex)
}
