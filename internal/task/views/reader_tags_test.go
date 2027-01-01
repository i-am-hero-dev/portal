package views

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

// A tag entry of a person follows its reader and has no agent mark; an older entry without
// the id reads as stored.
func TestActivity_ATagFollowsItsReader(t *testing.T) {
	t0 := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	task := &model.Task{CreatedAt: t0, TagHistory: []model.TagChange{
		{Key: "bot", By: "work agent", At: t0},
		{Key: "old", By: "you", At: t0.Add(time.Minute)},
		{Key: "home", By: "you", ByID: "bob", At: t0.Add(2 * time.Minute)},
		{Key: "home", Removed: true, By: "you", ByID: "bob", At: t0.Add(3 * time.Minute)},
	}}
	assert.Equal(t, []string{"bob"}, Others("alice", ActivityPeople(task, nil)))
	for want, reader := range map[string]Reader{
		"you":            {ID: "bob"},
		"Bob":            {ID: "alice", Names: map[string]string{"bob": "Bob"}},
		"another member": {ID: "alice"},
	} {
		ev := BuildActivity(task, nil, reader)
		require.Len(t, ev, 5)
		agent := ev[slices.IndexFunc(ev, func(e ActivityEvent) bool { return e.Text == "tagged bot" })]
		assert.Equal(t, "work agent", agent.Source)
		assert.True(t, agent.Agent)
		assert.Equal(t, []string{want, want, "you"}, []string{ev[0].Source, ev[1].Source, ev[2].Source})
		for _, e := range ev[:3] {
			assert.False(t, e.Agent, e.Text)
		}
	}
}
