package tags

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestRunTemplate(t *testing.T) {
	tag := func(v string) taskmodel.TagPair { return taskmodel.TagPair{Key: Template, Value: v} }
	hist := func(v, by string) taskmodel.TagChange {
		return taskmodel.TagChange{Key: Template, Value: v, By: by, At: utc.Now()}
	}
	cases := []struct {
		name string
		task taskmodel.Task
		want string
		err  string
	}{
		{"no tag", taskmodel.Task{}, "", ""},
		{"owner tagged", taskmodel.Task{Tags: []taskmodel.TagPair{tag("Go")}, TagHistory: []taskmodel.TagChange{hist("go", "you")}}, "go", ""},
		{"agent tagged", taskmodel.Task{Tags: []taskmodel.TagPair{tag("go")}, TagHistory: []taskmodel.TagChange{hist("go", "MCP · Claude Code")}}, "", "tagged by MCP · Claude Code"},
		{"owner then agent", taskmodel.Task{Tags: []taskmodel.TagPair{tag("go")}, TagHistory: []taskmodel.TagChange{hist("go", "you"), hist("go", "bot")}}, "", "tagged by bot"},
		{"no history", taskmodel.Task{Tags: []taskmodel.TagPair{tag("go")}}, "", "someone else"},
		{"two tags", taskmodel.Task{Tags: []taskmodel.TagPair{tag("go"), tag("node")}}, "", "more than one"},
		{"bad name", taskmodel.Task{Tags: []taskmodel.TagPair{tag("a b")}}, "", "not a template name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := RunTemplate(&c.task)
			if c.err != "" {
				require.ErrorContains(t, err, c.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

type fakeTemplates []string

func (f fakeTemplates) List(context.Context, string) ([]proto.VerifyTemplate, error) {
	out := make([]proto.VerifyTemplate, 0, len(f))
	for _, n := range f {
		out = append(out, proto.VerifyTemplate{Name: n})
	}
	return out, nil
}

func TestCheckTemplate(t *testing.T) {
	ctx := context.Background()
	l := fakeTemplates{"go", "jira-sync"}
	require.NoError(t, CheckTemplate(ctx, l, "HERO", "jira-sync"))
	require.NoError(t, CheckTemplate(ctx, l, "HERO", ""))
	require.ErrorContains(t, CheckTemplate(ctx, l, "HERO", "rust"), "no template rust; templates: go, jira-sync")
	require.ErrorContains(t, checkTemplateTag(ctx, l, "HERO", taskmodel.TagPair{Key: Template}), "needs a value")
	require.ErrorContains(t, RepoChecker{Templates: l}.CheckTag(ctx, &taskmodel.Task{}, taskmodel.TagPair{Key: Template, Value: "Rust"}), "no template rust")
}

// HERO-286 S5: a repeat occurrence's copied tag counts only with the
// owner's approval of that template on the task.
func TestRunTemplate_RepeatCopy(t *testing.T) {
	task := taskmodel.Task{
		Tags:       []taskmodel.TagPair{{Key: Template, Value: "jira-sync"}},
		TagHistory: []taskmodel.TagChange{{Key: Template, Value: "jira-sync", By: "repeat", At: utc.Now()}},
	}
	_, err := RunTemplate(&task)
	require.ErrorContains(t, err, "tagged by repeat")
	task.RunApproval = &taskmodel.RunApproval{Template: "other"}
	_, err = RunTemplate(&task)
	require.Error(t, err)
	task.RunApproval.Template = "jira-sync"
	got, err := RunTemplate(&task)
	require.NoError(t, err)
	assert.Equal(t, "jira-sync", got)
}
