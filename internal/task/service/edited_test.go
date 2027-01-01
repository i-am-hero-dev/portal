package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/actor"
)

func TestUpdate_AnEditHasATime(t *testing.T) {
	title, high, review := "Use the December export", "high", "review"
	run := actor.Actor{ID: "t1", Type: actor.TypeAgent, Name: "Run DEMO-1 · key 4eac1f"}
	for name, c := range map[string]struct {
		in   task.UpdateInput
		who  actor.Actor
		want bool
	}{
		"a new title":              {in: task.UpdateInput{Title: &title}, want: true},
		"another priority":         {in: task.UpdateInput{Priority: &high}, want: true},
		"an agent of the person":   {in: task.UpdateInput{Title: &title}, who: actor.Actor{ID: "t2", Type: actor.TypeAgent, Name: "writer-agent"}, want: true},
		"a run":                    {in: task.UpdateInput{Title: &title}, who: run},
		"iamhero":                  {in: task.UpdateInput{Title: &title}, who: actor.Actor{ID: "system", Type: actor.TypeSystem}},
		"nothing changed":          {in: task.UpdateInput{}},
		"a status has its history": {in: task.UpdateInput{Status: &review}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDepFixture()
			tk := f.add("DEMO-1", "in_progress")
			ctx := testCtx()
			if c.who.ID != "" {
				ctx = actor.Set(ctx, c.who)
			}
			got, err := f.service(t).Update(ctx, tk.ID.Hex(), &c.in)
			require.NoError(t, err)
			require.Equal(t, c.want, got.EditedAt != nil)
		})
	}
}
