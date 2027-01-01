package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

// The next review reads how an earlier finding is reached.
func TestPointLine_Reached(t *testing.T) {
	p := taskmodel.ReviewPoint{Severity: "should", What: "the list is empty", Reached: "a user opens it"}
	assert.Equal(t, "[should] the list is empty (reached: a user opens it)", pointLine(p))
}
