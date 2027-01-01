package followup

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// The findings about an ordinary task make one collector; those about the collector make none.
func TestFile_ACollectorGetsNoCollector(t *testing.T) {
	m, src := &mem{}, reviewed()
	rare := model.ReviewPoint{Severity: model.SeverityShould, Likelihood: model.LikelySometimes, What: "a rare order"}
	key := file(t, m, src, rare)
	require.NotEmpty(t, key)
	require.Len(t, m.tasks, 1)
	collector := m.tasks[0]

	other := model.ReviewPoint{Severity: model.SeverityShould, Likelihood: model.LikelyTheoretical, What: "another order"}
	s := New(m, m, free{}, "https://hub.test/")
	for _, verdict := range []string{"", "v1"} { // a session's review and a filing with an identity
		got, err := s.FileVerdict(context.Background(), collector, verdict, "a1b2c3d4", []model.ReviewPoint{rare, other})
		require.NoError(t, err)
		assert.Empty(t, got)
	}
	assert.Len(t, m.tasks, 1)

	// A task that a person made under the same name of creator is an ordinary one.
	theirs := reviewed()
	theirs.ID, theirs.Key = bson.NewObjectID(), "DEMO-9"
	theirs.CreatedBy = &model.Creator{Type: string(actor.TypeUser), ID: creatorID}
	assert.NotEmpty(t, file(t, m, theirs, rare))
}
