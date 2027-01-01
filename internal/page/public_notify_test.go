package page

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTell_APublicPageHasNoTask(t *testing.T) {
	var told []string
	s := &Service{}
	s.tell("alice", bson.NilObjectID) // nobody listens
	s.SetNotifier(func(tenantID, taskID string) { told = append(told, tenantID+":"+taskID) })
	id := bson.NewObjectID()
	s.tell("alice", id)
	s.tell("alice", bson.NilObjectID)
	require.Equal(t, []string{"alice:" + id.Hex(), "alice:"}, told)
}
