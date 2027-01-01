package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

// Two system tasks of one title: only the one that collects findings says so.
func TestSetCreated_OnlyACollectorSaysItCollects(t *testing.T) {
	for creator, want := range map[string]bool{taskmodel.FollowUpCreator: true, "repeat": false} {
		var v TaskView
		setCreated(&v, &taskmodel.Task{Title: "Review findings", CreatedBy: &taskmodel.Creator{Type: "system", ID: creator, Name: "iamhero"}})
		assert.Equal(t, "system", v.CreatedByType)
		assert.Equal(t, want, v.CollectsFindings, creator)
	}
}
