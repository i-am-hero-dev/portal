package service

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// The settings are read again in the turn of the send: it may have waited for seconds.
func TestSendToOrchestrator_TurnedOffWhileItWaited(t *testing.T) {
	set := &model.Settings{ProjectID: bson.NewObjectID(), OwnerID: "alice", On: true}
	server := miniredis.RunT(t)
	off := *set
	off.On = false
	s, letters := admitting(t, server, set, 0, &off)
	_, err := s.Tell(as("team", "alice"), &orchestrator.Letter{ProjectID: set.ProjectID, Text: "hello"})
	require.ErrorContains(t, err, "is off")
	assert.Empty(t, *letters)
}

func TestSendToOrchestrator_ABusyTurnStoresNothing(t *testing.T) {
	set := &model.Settings{ProjectID: bson.NewObjectID(), OwnerID: "alice", On: true}
	server := miniredis.RunT(t)
	s, letters := admitting(t, server, set, 0)
	require.NoError(t, server.Set("test:"+set.ProjectID.Hex(), "another send"))
	_, err := s.Tell(as("team", "alice"), &orchestrator.Letter{ProjectID: set.ProjectID, Text: "hello"})
	require.ErrorContains(t, err, "send it again")
	assert.Empty(t, *letters)
}
