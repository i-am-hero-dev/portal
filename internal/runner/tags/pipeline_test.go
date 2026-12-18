package tags

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestRunPipeline(t *testing.T) {
	tag := func(v string) taskmodel.TagPair { return taskmodel.TagPair{Key: Pipeline, Value: v} }
	hist := func(v, by string) taskmodel.TagChange {
		return taskmodel.TagChange{Key: Pipeline, Value: v, By: by, At: utc.Now()}
	}
	cases := []struct {
		name    string
		task    taskmodel.Task
		want    string
		wantErr string
	}{
		{"none", taskmodel.Task{}, "", ""},
		{"in review, no tag: the check", taskmodel.Task{Status: taskmodel.StatusReview}, "check@v1", ""},
		{"in review, owner's tag wins", taskmodel.Task{Status: taskmodel.StatusReview, Tags: []taskmodel.TagPair{tag("review@v1")}, TagHistory: []taskmodel.TagChange{hist("review@v1", "you")}}, "review@v1", ""},
		{"owner tagged", taskmodel.Task{Tags: []taskmodel.TagPair{tag("Review@v1")}, TagHistory: []taskmodel.TagChange{hist("review@v1", "you")}}, "review@v1", ""},
		{"agent tagged", taskmodel.Task{Tags: []taskmodel.TagPair{tag("review@v1")}, TagHistory: []taskmodel.TagChange{hist("review@v1", "Claude")}}, "", "tagged by Claude"},
		{"read-only check tagged by an agent", taskmodel.Task{Tags: []taskmodel.TagPair{tag("check@v1")}, TagHistory: []taskmodel.TagChange{hist("check@v1", "Claude")}}, "check@v1", ""},
		{"bad name", taskmodel.Task{Tags: []taskmodel.TagPair{tag("review")}}, "", "not a pipeline name"},
		{"two", taskmodel.Task{Tags: []taskmodel.TagPair{tag("a@v1"), tag("b@v1")}}, "", "more than one"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := RunPipeline(&c.task)
			if c.wantErr != "" {
				assert.ErrorContains(t, err, c.wantErr)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

