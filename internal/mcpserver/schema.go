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
	"reflect"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The schemas of a tool depend only on its Go types, and working them out is
// most of the cost of New, so one process does it once per type: schemaCache
// is the SDK's own cache, outputSchemas keeps our lenient output schemas (the
// SDK finds a given schema by its pointer). They are shared by every Server
// and must not be changed after they are stored.
var (
	schemaCache   = mcp.NewSchemaCache()
	outputSchemas sync.Map // reflect.Type -> *jsonschema.Schema
)

// lenientSchema returns the output schema of Out with extra properties
// allowed; nil when it cannot be derived.
func lenientSchema[Out any]() *jsonschema.Schema {
	typ := reflect.TypeFor[Out]()
	if v, ok := outputSchemas.Load(typ); ok {
		sch, _ := v.(*jsonschema.Schema)
		return sch
	}
	sch, err := jsonschema.For[Out](nil)
	if err != nil || sch == nil {
		return nil
	}
	allowExtraProperties(sch)
	v, _ := outputSchemas.LoadOrStore(typ, sch)
	sch, _ = v.(*jsonschema.Schema)
	return sch
}

// toolOutputs has the output schema of each tool by name, for tools/list. The
// schema follows from the tool's Go type, so all Servers of a process agree.
var toolOutputs sync.Map // string -> *jsonschema.Schema

// addTool is mcp.AddTool with a lenient output schema, which clients get from
// tools/list (tool_list.go). The SDK is not told of it: it would read every
// answer back from JSON, check it and write it again, which for a list of a
// whole project took most of the request. The schema and the answer come from
// the same Go type, so that check has nothing to find; the integration tests
// check the answers they read.
func addTool[In, Out any](s *mcp.Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if sch := lenientSchema[Out](); sch != nil {
		toolOutputs.Store(t.Name, sch)
	}
	name := t.Name
	gated := func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		if err := runGate(ctx, name, in, parentOfFrom(ctx)); err != nil {
			return nil, nil, err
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
