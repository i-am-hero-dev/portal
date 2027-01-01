// Package webhook — secret_runs.go keeps run secrets out of outbound
// webhooks (HERO-267). The hub only sees run secrets sealed for the runner,
// so it cannot mask their values in what the agent writes. Instead, once a
// run of a task got secrets, that task's events go out with ids only: a
// receiver learns that something changed and reads the rest through the
// API, where the owner's own token decides.
package webhook

import (
	"context"
	"encoding/json"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// SecretRuns answers whether a task had a run with secrets.
type SecretRuns interface {
	TaskHadSecrets(ctx context.Context, tenantID string, taskID bson.ObjectID) (bool, error)
}

// SetSecretRuns turns the check on (the hub wires the run storage).
func (s *Service) SetSecretRuns(r SecretRuns) { s.secretRuns = r }

// idsOnly is the payload of a task event of a secret-bearing task.
type idsOnly struct {
	ID        string `json:"id"`
	Key       string `json:"key,omitempty"`
	ProjectID string `json:"projectID,omitempty"`
	Status    string `json:"status,omitempty"`
	// Redacted tells the receiver why the rest is missing.
	Redacted string `json:"redacted"`
}

const redactedNote = "a run of this task had run secrets; fetch the task through the API"

// taskRef is the part of a task event we read to decide.
type taskRef struct {
	// SecretTaint: the task was made by a secret-bearing run (HERO-290).
	SecretTaint bool   `json:"secretTaint"`
	ID          string `json:"id"`
	Key         string `json:"key"`
	ProjectID   string `json:"projectID"`
	Status      string `json:"status"`
}

// payloadFor returns the event data to send: unchanged, or ids only for a
// task that had a secret-bearing run. A failed lookup also sends ids only
// (fail closed: a missing title beats a leaked secret).
func (s *Service) payloadFor(ctx context.Context, tenantID, eventType string, data json.RawMessage) any {
	if s.secretRuns == nil || !strings.HasPrefix(eventType, "task.") {
		return data
	}
	var ref taskRef
	if err := json.Unmarshal(data, &ref); err != nil {
		// Fail closed (HERO-290): an unreadable task event goes out empty.
		return idsOnly{Redacted: redactedNote}
	}
	if eventType == "task.comment.created" {
		return data // ids only already: commentID, taskID, authorID, type
	}
	oid, err := bson.ObjectIDFromHex(ref.ID)
	if err != nil {
		return idsOnly{ID: ref.ID, Key: ref.Key, Redacted: redactedNote}
	}
	if ref.SecretTaint {
		return idsOnly{ID: ref.ID, Key: ref.Key, ProjectID: ref.ProjectID, Status: ref.Status, Redacted: redactedNote}
	}
	had, err := s.secretRuns.TaskHadSecrets(ctx, tenantID, oid)
	if err != nil {
		logctx.L(ctx, s.log).Warn("secret run lookup failed; sending ids only", zap.Error(err))
		had = true
	}
	if !had {
		return data
	}
	return idsOnly{ID: ref.ID, Key: ref.Key, ProjectID: ref.ProjectID, Status: ref.Status, Redacted: redactedNote}
}
