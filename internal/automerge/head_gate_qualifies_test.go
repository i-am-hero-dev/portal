package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// The note names only a commit that a merge would take, and asking marks no verdict.
func TestHeadGate_QualifiesWritesNothing(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}
	for name, c := range map[string]struct {
		codexOnly, codexWorked, want bool
		by                           string
	}{
		"any ok":                   {by: "tok", want: true},
		"agent text, not of Codex": {by: "tok", codexOnly: true},
		"agent text, Codex took part in the work": {by: "tok", codexOnly: true, codexWorked: true, want: true},
		"agent text, of Codex":                    {by: codexSession, codexOnly: true, want: true},
		"of the author's model":                   {by: "same"},
	} {
		said := newVerdicts(t, "same")
		said.codex = c.codexWorked
		said.add(taskmodel.ReviewOK, sha1, c.by, actor.TypeAgent)
		ok, err := headGate(t, said, nil, task.ID).Qualifies(t.Context(), task, "alice/portal", sha1, c.codexOnly)
		require.NoError(t, err, name)
		assert.Equal(t, c.want, ok, name)
		assert.False(t, said.list[0].Review.NoSecondOpinion, name)
	}
}
