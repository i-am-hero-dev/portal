package attachment

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

func TestByAge_SameMomentOrderedByID(t *testing.T) {
	now := utc.Now()
	a := &Attachment{ID: bson.ObjectID{1}, CreatedAt: now}
	b := &Attachment{ID: bson.ObjectID{2}, CreatedAt: now}
	require.Negative(t, byAge(a, b))
	require.Positive(t, byAge(b, a), "the same moment is ordered by id")
}
