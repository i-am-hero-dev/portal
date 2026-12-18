package views

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
)

func TestTemplateLine(t *testing.T) {
	assert.Empty(t, templateLine(&model.Run{}))
	assert.Equal(t, "template go@v1 (shared)", templateLine(&model.Run{Template: "go", TemplateVersion: 1, TemplateLevel: "shared"}))
	r := &model.Run{Template: "jira-sync", TemplateVersion: 3, TemplateLevel: "project",
		TemplateSecrets: []string{"JIRA_TOKEN"}, TemplateHosts: []string{"*.atlassian.net"}, Scheduled: true}
	assert.Equal(t, "template jira-sync@v3 (project) · schedule", templateLine(r))
	assert.Equal(t, "secrets JIRA_TOKEN · hosts *.atlassian.net", templateAccess(r))
	assert.Empty(t, templateAccess(&model.Run{Template: "go"}))
}

// The line is escaped like every other run field.
func TestTemplateLine_Escaped(t *testing.T) {
	var b strings.Builder
	r := &model.Run{Template: "<img src=x onerror=alert(1)>", State: model.RunRunning, Mode: "auto"}
	if err := RunsFragment(RunsData{Runs: []*model.Run{r}}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	assert.NotContains(t, b.String(), "<img src=x")
	assert.Contains(t, b.String(), "template &lt;img src=x")
}

func TestRunsLine_ShowsStep(t *testing.T) {
	var b strings.Builder
	one := 1
	r := &model.Run{State: model.RunCleaned, Mode: "auto", ExitCode: &one, Step: "verify red · try 3 · errors 2 → 1 → 1"}
	if err := RunsFragment(RunsData{Runs: []*model.Run{r}}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	assert.Contains(t, b.String(), "verify red · try 3 · errors 2 → 1 → 1")
	assert.Contains(t, b.String(), ">failed<", "a red run is not a green cleaned")
}
