package mcpserver

import (
	"context"
	"fmt"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ScenarioResultIn is report_progress's answer to one scenario (HERO-140).
type ScenarioResultIn struct {
	ID           string   `json:"id" jsonschema:"the scenario id, S1, S2…"`
	Result       string   `json:"result" jsonschema:"pass, fail, partial or not_run"`
	EvidenceKind string   `json:"evidence_kind" jsonschema:"test, command, ui, reasoning or none"`
	Evidence     string   `json:"evidence,omitempty" jsonschema:"the evidence as text, max 2000: the real test or command output excerpt, the steps you checked; never just ok/done"`
	Link         string   `json:"link,omitempty" jsonschema:"https link to more evidence (CI run, log)"`
	Attachments  []string `json:"attachments,omitempty" jsonschema:"ui evidence only: ids of image attachments of this task (upload with attachment_upload_url), max 4"`
	Confidence   *int     `json:"confidence,omitempty" jsonschema:"how sure you are, 0-100; leave it out when you do not know"`
	Note         string   `json:"note,omitempty" jsonschema:"why: required for fail and not_run"`
}

// scenarioResults checks the answers against the task's scenarios and its
// attachments; a refusal names the scenario and the reason.
func (s *Server) scenarioResults(ctx context.Context, t *taskmodel.Task, in []ScenarioResultIn) ([]taskmodel.ScenarioResult, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]taskmodel.ScenarioResult, 0, len(in))
	for i := range in {
		r := &in[i]
		res := taskmodel.ScenarioResult{
			ID: strings.TrimSpace(r.ID), Result: r.Result, EvidenceKind: r.EvidenceKind, Evidence: r.Evidence,
			Link: strings.TrimSpace(r.Link), Attachments: r.Attachments, Note: r.Note,
		}
		if r.Confidence != nil {
			res.Confidence, res.ConfidenceSet = *r.Confidence, true
		}
		out = append(out, res)
	}
	if err := taskmodel.CheckScenarioResults(out, t.Scenarios); err != nil {
		return nil, errx.Validation(err.Error())
	}
	for i := range out {
		for _, id := range out[i].Attachments {
			if err := s.taskImage(ctx, t, id); err != nil {
				return nil, errx.Validation(fmt.Sprintf("%s: attachment %s %s", out[i].ID, id, err.Error()))
			}
		}
	}
	return out, nil
}

// taskImage: id is an image attachment of this very task (not another
// task's, not a project file).
func (s *Server) taskImage(ctx context.Context, t *taskmodel.Task, id string) error {
	if s.cfg.Attachments == nil {
		return fmt.Errorf("cannot be checked: attachments are off on this server")
	}
	a, err := s.cfg.Attachments.Get(ctx, id)
	if err != nil || a.TaskID != t.ID {
		return fmt.Errorf("is not an attachment of %s", t.Key)
	}
	if !strings.HasPrefix(a.ContentType, "image/") {
		return fmt.Errorf("is not an image (%s)", a.ContentType)
	}
	return nil
}
