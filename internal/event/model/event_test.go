package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewEvent(t *testing.T) {
	data := map[string]string{"key": "value"}

	evt, err := NewEvent("task.created", "tenant-1", "task-service", data)
	require.NoError(t, err)

	assert.NotEmpty(t, evt.EventID)
	assert.Equal(t, "task.created", evt.EventType)
	assert.Equal(t, "tenant-1", evt.TenantID)
	assert.False(t, evt.Timestamp.IsZero())
	assert.Equal(t, "task-service", evt.Meta.Source)
	assert.NotEmpty(t, evt.Meta.CorrelationID)
	assert.NotEqual(t, evt.EventID, evt.Meta.CorrelationID)

	// Verify data marshaled correctly
	var parsed map[string]string
	require.NoError(t, json.Unmarshal(evt.Data, &parsed))
	assert.Equal(t, "value", parsed["key"])
}

func TestNewEvent_JSONRoundtrip(t *testing.T) {
	evt, err := NewEvent("user.registered", "tenant-2", "auth-service", map[string]int{"count": 42})
	require.NoError(t, err)

	raw, err := json.Marshal(evt)
	require.NoError(t, err)

	var decoded Event
	require.NoError(t, json.Unmarshal(raw, &decoded))

	assert.Equal(t, evt.EventID, decoded.EventID)
	assert.Equal(t, evt.EventType, decoded.EventType)
	assert.Equal(t, evt.TenantID, decoded.TenantID)
	assert.Equal(t, evt.Meta.Source, decoded.Meta.Source)
	assert.Equal(t, evt.Meta.CorrelationID, decoded.Meta.CorrelationID)
}

func TestNewEvent_InvalidData(t *testing.T) {
	// channels cannot be marshaled to JSON
	_, err := NewEvent("test.event", "tenant", "source", make(chan int))
	assert.Error(t, err)
}

func TestNewEvent_EmptyEventType(t *testing.T) {
	_, err := NewEvent("", "tenant-1", "source", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "event type is required")
}

func TestNewEvent_EmptyTenantID(t *testing.T) {
	_, err := NewEvent("task.created", "", "source", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tenant ID is required")
}
