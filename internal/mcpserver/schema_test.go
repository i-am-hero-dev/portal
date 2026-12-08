package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
)

// Every object of every tool's output schema must allow extra properties, or
// a client connected before a deploy rejects results that carry a new field
// ("data/task must NOT have additional properties").
func TestOutputSchemas_AllowExtraProperties(t *testing.T) {
	srv, err := New(&Config{
		Tasks: stubTasks{}, LinkQueries: stubLinks{}, Comments: stubComments{}, Projects: stubProjects{}, Merger: stubMerger{},
		Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.mcp.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)

	checked := 0
	for _, tl := range res.Tools {
		if tl.OutputSchema == nil {
			continue
		}
		raw, err := json.Marshal(tl.OutputSchema)
		require.NoError(t, err)
		var schema any
		require.NoError(t, json.Unmarshal(raw, &schema))
		assertNoClosedObjects(t, tl.Name, schema)
		checked++
	}
	assert.Greater(t, checked, 5, "output schemas were inspected")

	// The task object specifically: get_task -> task, and nested source.
	for _, tl := range res.Tools {
		if tl.Name != "get_task" {
			continue
		}
		raw, err := json.Marshal(tl.OutputSchema)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"source"`, "get_task returns the source")
		assert.NotContains(t, string(raw), `"additionalProperties":false`)
		assert.Contains(t, string(raw), `"additionalProperties":true`)
	}
}

// assertNoClosedObjects walks a decoded schema and fails on any
// additionalProperties:false and on any object without additionalProperties
// set to true.
func assertNoClosedObjects(t *testing.T, tool string, node any) {
	t.Helper()
	switch v := node.(type) {
	case map[string]any:
		if v["type"] == "object" {
			assert.Equal(t, true, v["additionalProperties"], "%s: object schema must allow extra properties", tool)
		}
		for _, child := range v {
			assertNoClosedObjects(t, tool, child)
		}
	case []any:
		for _, child := range v {
			assertNoClosedObjects(t, tool, child)
		}
	}
}

// An output with a field the schema does not know validates against the
// lenient schema, which is what a client with a cached older schema does.
func TestOutputSchema_OldClientAcceptsNewField(t *testing.T) {
	out := map[string]any{"task": map[string]any{
		"key": "HERO-1", "id": "x", "project_key": "HERO", "title": "t", "status": "todo", "type": "chore", "priority": "low",
		"updated_at": "2026-11-26T00:00:00Z", "a_field_from_the_future": 1,
	}}
	sch, err := jsonschema.For[TaskOut](nil)
	require.NoError(t, err)
	strict, err := sch.Resolve(nil)
	require.NoError(t, err)
	require.Error(t, strict.Validate(out), "the SDK default schema is closed: this is the bug")

	allowExtraProperties(sch)
	lenient, err := sch.Resolve(nil)
	require.NoError(t, err)
	require.NoError(t, lenient.Validate(out))
}

func TestSourceConversion(t *testing.T) {
	got, err := toModelSource(&SourceIO{Kind: "meeting", Title: "S", At: "2026-11-26", Offset: "01:13:15", Quote: "q", URL: "obsidian://open?vault=v&file=m"})
	require.NoError(t, err)
	assert.Equal(t, 4395, got.Offset)
	require.NotNil(t, got.At)
	out := fromModelSource(got)
	assert.Equal(t, "01:13:15", out.Offset)
	assert.Equal(t, "2026-11-26", out.At)

	_, err = toModelSource(&SourceIO{Title: "S", Offset: "soon"})
	require.Error(t, err)
	_, err = toModelSource(&SourceIO{Title: "S", At: "yesterday"})
	require.Error(t, err)
	none, err := toModelSource(nil)
	require.NoError(t, err)
	assert.Nil(t, none)
	assert.Nil(t, fromModelSource(nil))
	assert.Equal(t, "", fromModelSource(&model.Source{Title: "x"}).Offset, "no offset is omitted")
}
