package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func TestMatches(t *testing.T) {
	tk := &model.Task{Status: "todo", Tags: []model.TagPair{{Key: "home"}, {Key: "client", Value: "acme"}}}
	done := &model.Task{Status: "done"}

	assert.True(t, matches(tk, &ListTasksIn{}))
	assert.True(t, matches(tk, &ListTasksIn{Status: "todo"}))
	assert.False(t, matches(tk, &ListTasksIn{Status: "review"}))
	assert.True(t, matches(tk, &ListTasksIn{Tag: "@Home"}), "tag filter is normalised like tags")
	assert.True(t, matches(tk, &ListTasksIn{Tag: "client"}))
	assert.False(t, matches(tk, &ListTasksIn{Tag: "office"}))
	assert.False(t, matches(tk, &ListTasksIn{Tag: "bad key!"}))
	assert.False(t, matches(done, &ListTasksIn{OpenOnly: true}))
	assert.True(t, matches(tk, &ListTasksIn{OpenOnly: true}))
}
