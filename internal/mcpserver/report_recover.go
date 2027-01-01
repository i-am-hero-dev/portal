package mcpserver

import (
	"context"
	"slices"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/logctx"
)

// stillHandedOver puts a task back in review that was there already when it was reported: the
// failed tests of the hand-over before may have moved it until this one was noted. After the
// note they cannot. It returns the status of the task and what to say about it.
func (s *Server) stillHandedOver(ctx context.Context, t *taskmodel.Task, status, note string, anyway bool) (string, string) {
	if t.WorkStatus() != taskmodel.StatusReview {
		return status, note
	}
	seen, err := s.cfg.Tasks.GetByID(ctx, t.ID.Hex())
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("read the task after its hand-over", zap.String("task", t.Key), zap.Error(err))
		return status, note
	}
	left, move := seen.WorkMove()
	if left != taskmodel.StatusInProgress || move == nil || !slices.Contains([]string{testtrain.ActorID, task.ReturnActorID}, move.ChangedBy) {
		return status, note
	}
	// One write, made only while that move is still the last one of the work.
	cur := seen.WorkStatus()
	// Any way the workflow has from in progress will do: the walk it replaces took them all.
	after, err := task.UpdateCompared(ctx, s.cfg.Tasks, t.ID.Hex(), func(now *taskmodel.Task) (*task.UpdateInput, error) {
		cur = now.WorkStatus()
		if last, _ := now.WorkMove(); last != left || now.WorkRound() != seen.WorkRound() {
			return nil, nil //nolint:nilnil // somebody decided since
		}
		review := taskmodel.StatusReview
		return &task.UpdateInput{Status: &review, FromWorkStatus: true, ByPath: true, HandOverUnreported: anyway, HandOverChecked: true}, nil
	})
	if err != nil {
		return cur, notMoved(cur, taskmodel.StatusReview, err)
	}
	return after.WorkStatus(), note
}
