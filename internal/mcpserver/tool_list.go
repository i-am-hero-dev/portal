// Package mcpserver — tool_list.go keeps the written schemas of the tools.
//
// tools/list is the one costly request without a tool call: the SDK writes
// the input and output schema of every tool again for each client that
// connects, and that is nearly all of its time. A registered tool never
// changes, so its schemas are written once and sent as they are.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// writtenTools maps a registered tool to its copy with written schemas. The
// key is the registered pointer: a tool added later, or one that replaces
// another of the same name, is a new pointer and gets its own copy.
type writtenTools struct {
	m sync.Map // *mcp.Tool → *mcp.Tool
}

// middleware swaps the tools of a tools/list result for their written copies.
// The registered tools stay as they are: the SDK checks calls against them.
func (w *writtenTools) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		list, ok := res.(*mcp.ListToolsResult)
		if err != nil || !ok || list == nil {
			return res, err
		}
		for i, t := range list.Tools { // the slice is this request's own
			if list.Tools[i], err = w.get(t); err != nil {
				return nil, err
			}
		}
		return list, nil
	}
}

// get returns the written copy of t. Two first requests at once may both
// write it; they write the same.
func (w *writtenTools) get(t *mcp.Tool) (*mcp.Tool, error) {
	if c, ok := w.m.Load(t); ok {
		if written, isTool := c.(*mcp.Tool); isTool {
			return written, nil
		}
	}
	written := *t
	if out, ok := toolOutputs.Load(t.Name); ok && written.OutputSchema == nil {
		written.OutputSchema = out
	}
	for _, schema := range []*any{&written.InputSchema, &written.OutputSchema} {
		if *schema == nil {
			continue
		}
		raw, err := writeSchema(*schema)
		if err != nil {
			return nil, fmt.Errorf("write a schema of tool %s: %w", t.Name, err)
		}
		*schema = raw
	}
	w.m.Store(t, &written)
	return &written, nil
}

// writtenSchemas keeps the JSON of the schemas that every Server of the
// process shares (schema.go), so a second Server does not write them again.
var writtenSchemas sync.Map // *jsonschema.Schema -> json.RawMessage

// writeSchema returns the JSON of a tool's schema.
func writeSchema(schema any) (json.RawMessage, error) {
	shared, ok := schema.(*jsonschema.Schema)
	if !ok {
		return json.Marshal(schema)
	}
	if v, found := writtenSchemas.Load(shared); found {
		if raw, isRaw := v.(json.RawMessage); isRaw {
			return raw, nil
		}
	}
	raw, err := json.Marshal(shared)
	if err != nil {
		return nil, err
	}
	writtenSchemas.Store(shared, json.RawMessage(raw))
	return raw, nil
}
