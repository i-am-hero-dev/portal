package mcpserver

import (
	"context"
	"fmt"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ScenarioIn is one acceptance scenario sent to update_task: id of an
// existing one to keep or edit, none for a new one (HERO-139).
type ScenarioIn struct {
	ID   string `json:"id,omitempty" jsonschema:"S1, S2…: an existing scenario to keep (or edit, when the text differs); omit for a new one"`
	Text string `json:"text" jsonschema:"Gherkin: optional tag line (@test, @command, @ui, @prod, @ci or @manual), Scenario: <name>, Given/When, at least one Then; max 2000 characters. Empty keeps a @decided one as it is"`
}

// ScenarioView is a scenario in get_task and the write tools' replies.
type ScenarioView struct {
	ID        string `json:"id"`
	Tag       string `json:"tag"`
	Text      string `json:"text"`
	Author    string `json:"author"`
	UpdatedAt string `json:"updated_at"`
	// Question is the one whose answer a @decided scenario is.
	Question string `json:"question,omitempty"`
	// AddedDuringWork: the session holding the claim added it while it
	// worked; it is out of the score until the owner accepts its answer.
	AddedDuringWork bool `json:"added_during_work,omitempty"`
	// MachineCheck is the @prod check iamhero ran itself (HERO-145).
	MachineCheck *MachineCheckView `json:"machine_check,omitempty"`
	// CICheck is the GitHub check run of a @ci scenario (HERO-144).
	CICheck *CICheckView `json:"ci_check,omitempty"`
}

func scenariosView(t *taskmodel.Task) []ScenarioView {
	if len(t.Scenarios) == 0 {
		return nil
	}
	out := make([]ScenarioView, 0, len(t.Scenarios))
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		out = append(out, ScenarioView{ID: sc.ID, Tag: sc.Tag, Text: sc.Text, Author: sc.AuthorName, Question: sc.Question, UpdatedAt: sc.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"), AddedDuringWork: sc.AddedDuringWork, MachineCheck: machineCheckView(t.ProdCheckOf(sc.ID)), CICheck: ciCheckView(t.CICheckOf(sc.ID))})
	}
	return out
}

// setScenarios replaces a task's scenarios through the task service. The
// claim holder may only add there; a change or removal is refused (403).
func (s *Server) setScenarios(ctx context.Context, taskID string, items []task.ScenarioInput) error {
	ed, ok := s.cfg.Tasks.(task.ScenarioEditor)
	if !ok {
		return errx.Validation("scenarios are not available on this server")
	}
	if items == nil {
		items = []task.ScenarioInput{}
	}
	_, err := ed.SetScenarios(ctx, taskID, items)
	return err
}

// checkScenarios runs setScenarios' checks without storing, so update_task
// can refuse the whole call before its first write.
func (s *Server) checkScenarios(ctx context.Context, taskID string, items []task.ScenarioInput) error {
	ed, ok := s.cfg.Tasks.(task.ScenarioEditor)
	if !ok {
		return errx.Validation("scenarios are not available on this server")
	}
	if items == nil {
		items = []task.ScenarioInput{}
	}
	return ed.CheckScenarios(ctx, taskID, items)
}

func scenarioInputs(in []ScenarioIn) []task.ScenarioInput {
	out := make([]task.ScenarioInput, 0, len(in))
	for _, sc := range in {
		out = append(out, task.ScenarioInput{ID: sc.ID, Text: sc.Text})
	}
	return out
}

// newScenarios are create_task's scenario texts as inputs.
func newScenarios(texts []string) []task.ScenarioInput {
	out := make([]task.ScenarioInput, 0, len(texts))
	for _, t := range texts {
		out = append(out, task.ScenarioInput{Text: t})
	}
	return out
}

// createdButScenarios: the task exists already, so say so, or the agent
// creates it again.
func createdButScenarios(key string, err error) error {
	return errx.Validation(fmt.Sprintf("task %s was created, but its scenarios were refused: %s; fix them with update_task, do not create the task again", key, err.Error()))
}
