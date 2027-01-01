package service

import (
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// externalSource names the task's origin: its source kind (meeting, chat,
// email...), else the type of an external reference (github-issue, jira,
// slack). Only fixed words are returned, never free text from the task.
func externalSource(t *taskmodel.Task) string {
	if t.Source != nil && t.Source.Kind != "" {
		return t.Source.Kind
	}
	for i := range t.References {
		switch ty := t.References[i].SourceType; ty {
		case taskmodel.SourceGitHubIssue, taskmodel.SourceJira, taskmodel.SourceSlack:
			return strings.TrimSpace(string(ty))
		}
	}
	return ""
}
