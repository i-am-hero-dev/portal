package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// addTries is how often scenarios are added when somebody else changes those of the
// task at the same moment.
const addTries = 5

// AddScenarios appends the tests of a review to the task's scenarios (see task.ScenarioEditor). What was
// there is read together with the revision that the write asks for, so a change of
// somebody else in between is never undone: the write is refused and tried again on
// the list as it is then.
func (s *TaskService) AddScenarios(ctx context.Context, taskID string, texts []string) (added, left int, err error) {
	store, ok := s.storage.(scenarioStore)
	if !ok {
		return 0, 0, errors.New("this storage cannot keep scenarios")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return 0, 0, task.ErrTaskNotFound
	}
	for range addTries {
		t, ferr := s.storage.FindByID(ctx, oid)
		if ferr != nil {
			return 0, 0, ferr
		}
		var items []task.ScenarioInput
		items, added, left = withScenarios(t.Scenarios, texts)
		if added == 0 {
			return 0, left, nil
		}
		p, perr := planOn(ctx, t, items)
		if perr != nil {
			return 0, 0, perr
		}
		for i := range p.log {
			p.log[i].Review = true
		}
		var de *errx.Error
		if _, err = s.storeScenarios(ctx, store, p); err == nil {
			return added, left, nil
		} else if !errors.As(err, &de) || de.Kind() != errx.KindConflict {
			return 0, 0, err
		}
	}
	return 0, 0, fmt.Errorf("add scenarios, %d tries: %w", addTries, err)
}

// withScenarios is the list with the texts that it does not have yet, while a task
// takes more. left are those that did not fit.
func withScenarios(have []model.Scenario, texts []string) (items []task.ScenarioInput, added, left int) {
	written := 0 // one that a decision took out takes no place
	for i := range have {
		if !have[i].Decided() {
			written++
		}
		items = append(items, task.ScenarioInput{ID: have[i].ID, Text: have[i].Text})
	}
	for _, text := range texts {
		switch {
		case slices.ContainsFunc(items, func(in task.ScenarioInput) bool { return in.Text == text }):
		case written >= model.MaxScenarios:
			left++
		default:
			items = append(items, task.ScenarioInput{Text: text})
			added++
			written++
		}
	}
	return items, added, left
}
