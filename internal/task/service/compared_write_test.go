package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// A save that was compared with the task holds only while nobody writes it: not
// before the service reads it, and not between that read and the write. Without
// a comparison the input is applied to the newer task.
func TestUpdate_AgentWritesBetweenReadAndWrite(t *testing.T) {
	str := func(v string) *string { return &v }
	for name, tc := range map[string]struct {
		compared, late bool // late: the agent writes after the service's read
		title          string
		err            error
	}{
		"compared, written before the read":      {compared: true, title: "The task", err: task.ErrTaskChanged},
		"compared, written before the write":     {compared: true, late: true, title: "The task", err: task.ErrTaskChanged},
		"not compared, written before the write": {late: true, title: "Mine"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBoard(t)
			ctx := as(alice)
			x := b.child(ctx, b.svc, b.project(alice).ID.Hex(), nil, "The task")
			seen := b.read(x.ID)
			agent := func() {
				_, err := b.svc.Update(ctx, x.ID.Hex(), &task.UpdateInput{Description: str("from the agent"), Priority: str(model.PriorityHigh)})
				require.NoError(t, err)
			}
			if tc.late {
				came := false
				b.update = func(_ context.Context, _ *model.Task, write func() error) error {
					if !came {
						came = true
						agent()
					}
					return write()
				}
			} else {
				agent()
			}
			in := &task.UpdateInput{Title: str("Mine")}
			if tc.compared {
				in.From = seen
			}
			_, err := b.service().Update(ctx, x.ID.Hex(), in)
			require.ErrorIs(t, err, tc.err)
			got := b.read(x.ID)
			require.Equal(t, []string{tc.title, "from the agent", model.PriorityHigh}, []string{got.Title, got.Description, got.Priority})
		})
	}
}
