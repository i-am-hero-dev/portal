package service

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// TaskSource returns where the task's words came from when that is outside
// the owner's own hand, "" when the owner wrote it. A task made from a
// meeting, an email or an outside issue carries someone else's text, and an
// agent run acts on it: the Run button shows the source (HERO-263).
func (s *Runs) TaskSource(ctx context.Context, taskID bson.ObjectID) (string, error) {
	t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return "", err
	}
	return externalSource(t), nil
}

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
