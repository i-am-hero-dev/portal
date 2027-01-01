package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func TestCreator(t *testing.T) {
	ctx := actor.Set(testCtx(), actor.Actor{ID: "tok#s1", Type: actor.TypeAgent, Name: "planner"})
	assert.Equal(t, &taskmodel.Creator{ID: "tok#s1", Type: "agent", Name: "planner"}, creator(ctx, &task.CreateInput{}))
	assert.Equal(t, "system", creator(ctx, &task.CreateInput{DatesCopied: true}).Type, "the next occurrence is not the closing agent's")
	assert.Equal(t, "user", creator(testCtx(), &task.CreateInput{}).Type)
	assert.Equal(t, "unknown", (*taskmodel.Creator)(nil).By())
}
