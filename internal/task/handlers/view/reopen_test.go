package view

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

// HERO-130: a done task can go back to any open status in one step.
func TestReopenTargets(t *testing.T) {
	assert.Equal(t, []string{"todo", "in_progress", "review"}, reopenTargets(taskmodel.DefaultWorkflow()))
}
