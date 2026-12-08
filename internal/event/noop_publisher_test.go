package event

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
)

func TestNoopPublisher_Publish(t *testing.T) {
	pub := NewNoopPublisher(zap.NewNop())

	evt, err := model.NewEvent("test.event", "tenant-1", "test-source", map[string]string{"key": "val"})
	assert.NoError(t, err)

	err = pub.Publish(context.Background(), evt)
	assert.NoError(t, err)
}
