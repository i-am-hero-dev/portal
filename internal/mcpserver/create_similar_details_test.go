package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Two actions on the same pull request and tasks are two pieces of work.
func TestSimilarOpen_SharedCitationsAloneDoNotBlock(t *testing.T) {
	project := bson.NewObjectID()
	idx := projectIndex{
		"other":       {ID: bson.NewObjectID(), Key: "SIDE"},
		project.Hex(): {ID: project, Key: "DEMO"},
	}
	draft := &taskmodel.Task{ProjectID: project, Title: "Revert PR #42 SIDE-123 DEMO-456"}
	open := &taskmodel.Task{ProjectID: project, Title: "Deploy PR #42 SIDE-123 DEMO-456", Status: "todo"}

	assert.Empty(t, similarOpen(draft, []*taskmodel.Task{open}, idx))
}

// Five shared stems of six are not enough when only two of them are words.
func TestSharedDetails_NumbersDoNotReplaceAThirdWord(t *testing.T) {
	assert.False(t, sharedDetails("Invoice export 12 40 2026 Berlin", "Invoice export 12 40 2026 Paris"))
	assert.True(t, sharedDetails("Invoice export totals 12 40 Berlin", "Invoice export totals 12 40 Paris"))
}
