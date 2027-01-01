package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// fieldMap turns zap fields into name → value for assertions.
func fieldMap(fs []zap.Field) map[string]any {
	enc := zapcore.NewMapObjectEncoder()
	for _, f := range fs {
		f.AddTo(enc)
	}
	return enc.Fields
}

func TestCallFields(t *testing.T) {
	ctx := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "MCP · Claude Code"})
	args, _ := json.Marshal(map[string]string{"task_key": "ACME-1", "body": "secret text"})
	p := &mcp.CallToolParamsRaw{Name: "update_task", Arguments: args}

	m := fieldMap(callFields(ctx, p, &mcp.CallToolResult{}, nil, time.Millisecond))
	assert.Equal(t, "update_task", m["tool"])
	assert.Equal(t, "tok1", m["actorID"])
	assert.Equal(t, "MCP · Claude Code", m["actorName"])
	assert.Equal(t, "ACME-1", m["taskKey"])
	assert.Equal(t, "ok", m["outcome"])
	for _, v := range m {
		if s, ok := v.(string); ok {
			assert.NotContains(t, s, "secret", "arguments are never logged")
		}
	}

	bad, _ := json.Marshal(map[string]string{"task_key": "x\nfake log line"})
	m = fieldMap(callFields(ctx, &mcp.CallToolParamsRaw{Name: "get_task", Arguments: bad}, &mcp.CallToolResult{IsError: true}, nil, 0))
	assert.NotContains(t, m, "taskKey", "a non-key task_key is dropped")
	assert.Equal(t, "tool_error", m["outcome"])

	m = fieldMap(callFields(ctx, &mcp.CallToolParamsRaw{Name: "get_task"}, nil, errors.New("boom"), 0))
	assert.Equal(t, "protocol_error", m["outcome"])
}

// The logged task key accepts every generated key shape.
func TestCallFields_EveryGeneratedKeyShape(t *testing.T) {
	for _, key := range []string{"A-1", "HERO-12", "ABCDEFGHIJ12-5"} {
		args, _ := json.Marshal(map[string]string{"task_key": key})
		m := fieldMap(callFields(context.Background(), &mcp.CallToolParamsRaw{Name: "get_task", Arguments: args}, &mcp.CallToolResult{}, nil, 0))
		assert.Equal(t, key, m["taskKey"])
	}
}
