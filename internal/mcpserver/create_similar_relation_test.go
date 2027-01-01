package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Only a pull request or a task of a project of the tenant is a shared incident.
func TestCreateSimilarity_OnlyRealReferences(t *testing.T) {
	id := bson.NewObjectID()
	idx := projectIndex{id.Hex(): &projectmodel.Project{ID: id, Key: "DEMO"}}
	for name, c := range map[string]struct {
		ref  string
		want bool
	}{
		"a task of the project": {ref: "DEMO-12", want: true},
		"a pull request":        {ref: "PR #42", want: true},
		"an encoding":           {ref: "UTF-8"},
		"a key of nobody":       {ref: "ACME-12"},
	} {
		draft := &taskmodel.Task{ProjectID: id, Title: "Show names in the page footer", Description: c.ref}
		other := &taskmodel.Task{ProjectID: id, Title: "Page footer wraps on a phone", Description: c.ref, Status: "todo"}
		assert.Equal(t, c.want, len(similarOpen(draft, []*taskmodel.Task{other}, idx)) == 1, name)
	}
}

// The same three are named whatever order the lookup returns, and the others are counted.
func TestSeparateTask_NamesTheOldestAndCountsTheRest(t *testing.T) {
	id := bson.NewObjectID()
	draft := &taskmodel.Task{ProjectID: id, Title: "Fix login redirect"}
	var pool []*taskmodel.Task
	for _, key := range []string{"DEMO-1", "DEMO-2", "DEMO-3", "DEMO-4", "DEMO-5"} {
		pool = append(pool, &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: id, Key: key, Title: draft.Title, Status: "todo"})
	}
	pool[0], pool[4] = pool[4], pool[0]
	_, err := separateTask(&CreateTaskIn{}, similarOpen(draft, pool, nil), "")
	require.ErrorContains(t, err, "similar open work: [DEMO-1,DEMO-2,DEMO-3]")
	require.ErrorContains(t, err, "(2 more not listed)")
}

func TestCreateTask_DeclaredRelationsAreNoDuplicates(t *testing.T) {
	got := declaredRelations(&CreateTaskIn{ParentKey: "demo-1", DependsOn: []string{"DEMO-2"}, Links: []LinkIO{
		{Kind: taskmodel.LinkChecks, URL: "DEMO-3"}, {Kind: "other", URL: "DEMO-4"},
	}})
	for key, want := range map[string]bool{"DEMO-1": true, "DEMO-2": true, "DEMO-3": true, "DEMO-4": false, "DEMO-12": false} {
		assert.Equal(t, want, got[key], key)
	}
}
