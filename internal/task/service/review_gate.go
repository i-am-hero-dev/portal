package service

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// maxOwnerAsked bounds the agent's quote of the owner's request.
const maxOwnerAsked = 500

// SetReviewGate turns the review of agent-made tasks on or off. Off (the
// default) means no task is ever locked or marked.
func (s *TaskService) SetReviewGate(on bool) { s.reviewOn = on }

// startReview marks a new task for review against the project PRD when an
// agent made it. The mark is part of the insert, so there is no moment when the
// task exists, unreviewed and claimable. It applies only when the gate is on,
// the actor is an agent and the project has a PRD: the owner's own tasks, the
// system's subtasks and projects with no stated purpose have nothing to be
// judged against. An agent's claim that the owner asked for the task does not
// skip the review: nothing the hub holds can prove the owner's words (a
// session transcript is uploaded by the agent itself), so the quote is only
// stored with the review, shown to the reviewer as an unverified claim and
// listed for the owner.
func (s *TaskService) startReview(ctx context.Context, t *taskmodel.Task, proj *model.Project, in *task.CreateInput) {
	if !s.reviewOn || strings.TrimSpace(proj.PRD) == "" {
		return
	}
	if actor.FromContext(ctx, tenant.MustGet(ctx)).Type != actor.TypeAgent {
		return
	}
	t.PRDReview = &taskmodel.PRDReview{
		State: taskmodel.PRDReviewPending, Gen: bson.NewObjectID().Hex(), At: utc.Now(),
		OwnerAsked: truncateRunes(strings.TrimSpace(in.OwnerAsked), maxOwnerAsked),
	}
}

// truncateRunes cuts s to at most n runes.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// refuseWhileAwaitingReview stops an agent from moving a task out of its status
// while the review of it is pending, exactly as claim_task is refused: a move to
// in_progress through update_task or any other mover would otherwise be a way
// round the lock. It sits here, in the one place every status change passes,
// not in a tool. The owner and the system (the reviewer's own verdict) are not
// stopped.
func (s *TaskService) refuseWhileAwaitingReview(ctx context.Context, t *taskmodel.Task, in *task.UpdateInput) error {
	if in.Status == nil || strings.EqualFold(strings.TrimSpace(*in.Status), t.Status) || !t.PRDReview.Awaiting(utc.Now()) {
		return nil
	}
	if actor.FromContext(ctx, tenant.MustGet(ctx)).Type != actor.TypeAgent {
		return nil
	}
	return task.ErrAwaitingReview
}
