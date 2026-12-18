package view

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
)

type listPeople []task.Person

func (l listPeople) Members(context.Context) ([]task.Person, error) { return l, nil }

// The name shown comes from the directory; a person the directory does
// not know (left the workspace) and a missing directory both show "member",
// and an unassigned task gets no name at all.
func TestAssigneeName(t *testing.T) {
	ctx := context.Background()
	people := listPeople{{ID: "u1", Name: "Alice"}}
	log := zap.NewNop()

	assert.Equal(t, "Alice", assigneeName(ctx, people, log, "u1"))
	assert.Equal(t, "member", assigneeName(ctx, people, log, "gone"))
	assert.Equal(t, "member", assigneeName(ctx, nil, log, "u1"))
	assert.Empty(t, assigneeName(ctx, people, log, ""))
}
