package event

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
)

// stubPublisher captures published events for testing.
type stubPublisher struct {
	events []*model.Event
}

func (p *stubPublisher) Publish(_ context.Context, evt *model.Event) error {
	p.events = append(p.events, evt)
	return nil
}

func (p *stubPublisher) Close() error { return nil }

func TestRequestReplyBridge_RequestAndResponse(t *testing.T) {
	pub := &stubPublisher{}
	bridge := NewRequestReplyBridge(pub, zap.NewNop())

	// Create a request event.
	reqEvt, err := model.NewEvent("test.request", "tenant-1", "test", map[string]string{"q": "hello"})
	require.NoError(t, err)

	correlationID := reqEvt.Meta.CorrelationID

	// Simulate async response in a goroutine.
	go func() {
		time.Sleep(10 * time.Millisecond)
		respData, _ := json.Marshal(map[string]string{"answer": "world"})
		envelope := &ReplyEnvelope{
			CorrelationID: correlationID,
			Data:          respData,
		}
		respEvtData, _ := json.Marshal(envelope)
		respEvt := &model.Event{Data: respEvtData}
		_ = bridge.HandleResponse(context.Background(), respEvt)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	reply, err := bridge.Request(ctx, reqEvt)
	require.NoError(t, err)
	assert.Equal(t, correlationID, reply.CorrelationID)
	assert.Empty(t, reply.Error)

	var data map[string]string
	require.NoError(t, json.Unmarshal(reply.Data, &data))
	assert.Equal(t, "world", data["answer"])

	// Publisher should have received the request event.
	require.Len(t, pub.events, 1)
}

func TestRequestReplyBridge_Timeout(t *testing.T) {
	pub := &stubPublisher{}
	bridge := NewRequestReplyBridge(pub, zap.NewNop())

	reqEvt, err := model.NewEvent("test.request", "tenant-1", "test", "data")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	reply, err := bridge.Request(ctx, reqEvt)
	require.Error(t, err)
	assert.Nil(t, reply)
	assert.Contains(t, err.Error(), "timed out")
}

func TestRequestReplyBridge_ResponseWithError(t *testing.T) {
	pub := &stubPublisher{}
	bridge := NewRequestReplyBridge(pub, zap.NewNop())

	reqEvt, err := model.NewEvent("test.request", "tenant-1", "test", "data")
	require.NoError(t, err)

	go func() {
		time.Sleep(5 * time.Millisecond)
		envelope := &ReplyEnvelope{
			CorrelationID: reqEvt.Meta.CorrelationID,
			Error:         "qdrant down",
		}
		respData, _ := json.Marshal(envelope)
		_ = bridge.HandleResponse(context.Background(), &model.Event{Data: respData})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	reply, err := bridge.Request(ctx, reqEvt)
	require.NoError(t, err)
	assert.Equal(t, "qdrant down", reply.Error)
}

func TestRequestReplyBridge_OrphanedResponse(t *testing.T) {
	pub := &stubPublisher{}
	bridge := NewRequestReplyBridge(pub, zap.NewNop())

	// Response with no pending request — should not panic.
	envelope := &ReplyEnvelope{CorrelationID: "no-such-request"}
	respData, _ := json.Marshal(envelope)
	err := bridge.HandleResponse(context.Background(), &model.Event{Data: respData})
	assert.NoError(t, err) // acked, no error
}
