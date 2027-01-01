package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// ciStore writes one @ci scenario's check run (the Mongo storage has it).
type ciStore interface {
	UpsertCICheck(ctx context.Context, taskID bson.ObjectID, c model.CICheck) error
}

// RecordCheckRun keeps a completed GitHub check run as the machine result of
// the task's @ci scenarios whose `check:` name equals the run's name
// (HERO-144). ctx carries the tenant (the delivery service resolved it from
// the GitHub installation). A run that matches no @ci scenario, is neutral
// or skipped, is older than the stored one or repeats it (GitHub redelivers)
// changes nothing and publishes nothing.
func (s *TaskService) RecordCheckRun(ctx context.Context, taskID bson.ObjectID, run delivery.CheckRun) error { //nolint:gocritic // matches the CIRecorder interface; AppID (HERO-263) made it larger
	store, ok := s.storage.(ciStore)
	if !ok {
		return fmt.Errorf("this storage cannot keep CI checks")
	}
	t, err := s.storage.FindByID(ctx, taskID)
	if err != nil {
		return err
	}
	updates := t.CheckRunUpdates(model.CIRun{Name: run.Name, Conclusion: run.Conclusion, URL: run.URL, SHA: run.SHA, AppID: run.AppID, At: run.At, CommitUnix: run.CommitUnix})
	if len(updates) == 0 {
		return nil
	}
	var failed error
	for i := range updates {
		if failed = store.UpsertCICheck(ctx, taskID, updates[i]); failed != nil {
			break // the results before it are stored, and it may be too: only its answer was lost
		}
	}
	// Open pages learn of the result the way they learn of any task change.
	ctx = answerby.PastRequest(ctx) // also when the caller is gone
	fresh, err := s.storage.FindByID(ctx, taskID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("reload task after ci check failed", zap.Error(err), zap.String("key", t.Key))
		return failed // what is stored stays, only the live refresh is missed
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh, "scenarios", "report")
	if failed != nil {
		return failed
	}
	logctx.L(ctx, s.log).Info("ci check recorded", zap.String("key", t.Key), zap.String("check", run.Name), zap.String("conclusion", run.Conclusion))
	return nil
}
