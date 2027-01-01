package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// verdictStore writes the owner's verdicts (the Mongo storage has it).
type verdictStore interface {
	SetVerdict(ctx context.Context, taskID bson.ObjectID, revs model.ScenarioRevs, scenarioID string, v *model.ScenarioVerdict, log model.ScenarioChange) error
}

// maxVerdictNote bounds the owner's note on a verdict.
const maxVerdictNote = 1000

// SetVerdict records the owner's accept or reject of one scenario of a task
// in review or done (HERO-142). Only a person may judge: an agent (MCP or
// API token) is refused, else the implementer could accept its own work.
// verdict "" clears it. revs names what the owner saw.
func (s *TaskService) SetVerdict(ctx context.Context, taskID string, revs model.ScenarioRevs, scenarioID, verdict, note string) (*model.Task, error) {
	store, ok := s.storage.(verdictStore)
	if !ok {
		return nil, fmt.Errorf("this storage cannot keep verdicts")
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	if who.Type != actor.TypeUser {
		return nil, errx.Forbidden("only the owner judges scenarios")
	}
	if verdict != "" && verdict != model.VerdictAccepted && verdict != model.VerdictRejected {
		return nil, errx.Validation("verdict must be accepted or rejected")
	}
	if len([]rune(note)) > maxVerdictNote {
		return nil, errx.Validation(fmt.Sprintf("the note is max %d characters", maxVerdictNote))
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if t.WorkStatus() != model.StatusReview && t.Status != model.StatusDone {
		return nil, errx.Validation("scenarios are judged once the task is in review or done")
	}
	at := slices.IndexFunc(t.Scenarios, func(sc model.Scenario) bool { return sc.ID == scenarioID })
	if at < 0 {
		return nil, errx.Validation("no scenario " + scenarioID + " on this task")
	}
	seen := revs.Heads
	revs.Heads = "" // the task has none to compare with
	if revs != t.ScenarioRevs() {
		return nil, task.ErrVerdictOutdated
	}
	now := utc.Now()
	var judged *model.ScenarioVerdict // nil: clear this scenario's verdict
	logEntry := model.ScenarioChange{ID: scenarioID, Action: verdict, After: note, By: whoName(who), ByID: personID(ctx), At: now}
	if verdict == "" {
		logEntry.Action = "verdict cleared"
	} else {
		v := model.ScenarioVerdict{ID: scenarioID, Verdict: verdict, Note: note, By: whoName(who), ByID: who.ID, At: now}
		// A machine result (prod check or GitHub check run) overrode what the
		// agent said, so the verdict does not judge the agent's claim: leave
		// Claimed empty and it stays out of calibration (HERO-144).
		machine := t.ProdCheckOf(scenarioID) != nil || t.CICheckOf(scenarioID) != nil
		for i := range t.LastAnswers {
			if machine {
				break
			}
			if a := &t.LastAnswers[i]; a.ID == scenarioID {
				v.Claimed = a.Result + "/" + a.EvidenceKind
				v.Confidence, v.ConfidenceSet = a.Confidence, a.ConfidenceSet
				v.Agent = cmp.Or(a.By, t.LastAnswersBy)
			}
		}
		if t.Scenarios[at].Tag == "ci" {
			if v.Heads, err = s.headsSeen(ctx, t, seen); err != nil {
				return nil, err
			}
		}
		judged = &v
	}
	// Only this scenario's verdict is written (atomically in the storage), so
	// quick verdicts on two scenarios cannot erase each other. It is about what the
	// owner saw: when that changed since the read above, nothing is stored either.
	err = store.SetVerdict(ctx, oid, revs, scenarioID, judged, logEntry)
	if errors.Is(err, task.ErrAnswersChanged) {
		return nil, task.ErrVerdictOutdated
	}
	if err != nil {
		return nil, err
	}
	fresh, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	// Open task pages and lists learn of the verdict like of any task change.
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh, "scenarios", "report")
	return fresh, nil
}

// CanMoveTo checks the project's workflow for a move of the task to status
// and changes nothing: validateStatusTransition runs on a copy.
func (s *TaskService) CanMoveTo(ctx context.Context, taskID, status string) error {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	cp := *t // validateStatusTransition sets the status on its argument
	return s.validateStatusTransition(ctx, &cp, status, &task.UpdateInput{})
}
