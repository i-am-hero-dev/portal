// Package mcpserver — schema.go registers tools with an output schema that
// tolerates fields added later.
//
// The Go MCP SDK derives each tool's output schema from the result struct and
// marks every object "additionalProperties": false. MCP clients cache that
// schema from the moment they connect and validate every result against it,
// so a deploy that adds a field to TaskView makes every already-connected
// client reject get_task with "data/task must NOT have additional
// properties" until it reconnects (seen 2026-11-26). Setting
// additionalProperties to true on every object of the output schema turns a
// new field into something old clients ignore. Input schemas stay strict:
// a mistyped argument must still be an error the agent can read.
package mcpserver

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// addTool is mcp.AddTool with a lenient output schema. A tool that already
// has an explicit OutputSchema, or whose schema cannot be derived, is
// registered as the SDK would do it.
func addTool[In, Out any](s *mcp.Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if t.OutputSchema == nil {
		if sch, err := jsonschema.For[Out](nil); err == nil && sch != nil {
			allowExtraProperties(sch)
			t.OutputSchema = sch
		}
	}
	name := t.Name
	gated := func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		if err := runGate(ctx, name, in, parentOfFrom(ctx)); err != nil {
			var zero Out
			return nil, zero, err
		}
		return h(ctx, req, maskRunInput(ctx, in))
	}
	mcp.AddTool(s, t, gated)
}

// allowExtraProperties sets additionalProperties: true on every object
// schema reachable from sch (properties, array items, definitions).
func allowExtraProperties(sch *jsonschema.Schema) {
	if sch == nil {
		return
	}
	if sch.Type == "object" || sch.Properties != nil {
		sch.AdditionalProperties = &jsonschema.Schema{} // marshals as true
	}
	for _, p := range sch.Properties {
		allowExtraProperties(p)
	}
	allowExtraProperties(sch.Items)
	for _, d := range sch.Defs {
		allowExtraProperties(d)
	}
	for _, group := range [][]*jsonschema.Schema{sch.PrefixItems, sch.AllOf, sch.AnyOf, sch.OneOf} {
		for _, g := range group {
			allowExtraProperties(g)
		}
	}
}
