package service

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/utc"
)

const (
	maxHoldText = 200
	maxLiftLine = 500
)

var (
	commitRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

	_ task.Holds = (*CommentServiceImpl)(nil)
)

// SetCommitStates registers what knows whether a commit is on production.
func (s *CommentServiceImpl) SetCommitStates(c task.CommitStates) { s.commits = c }

// SetHolds registers what a task waits for, so that a lift names every reason.
func (s *TaskService) SetHolds(h task.Holds) { s.holds = h }

// Holds implements task.Holds in at most five queries: those of readWaits, one of the
// delivery records when a task may wait for a deploy, and one of the comments when
// one was put on hold for a decision.
func (s *CommentServiceImpl) Holds(ctx context.Context, tasks []*model.Task) (map[bson.ObjectID]*task.Held, error) {
	f, err := s.readWaits(ctx, tasks)
	if err != nil || f == nil {
		return nil, err
	}
	live, err := s.liveCommits(ctx, f)
	if err != nil {
		return nil, err
	}
	decided, err := s.decided(ctx, f.tasks)
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	out := make(map[bson.ObjectID]*task.Held, len(f.tasks))
	for _, t := range f.tasks {
		h := &task.Held{Review: f.reviewWait(t)}
		reasons := t.HeldReasons(f.openKey, now)
		if r := f.backs[t.ID]; r != nil && t.CanBeHeld() && !t.Passed(r) {
			// A commit nobody has seen would hold the task for good.
			if _, known := live[t.ID][r.Ref]; r.Kind != model.HeldDeploy || known && !heldBy(t, r.Ref) {
				reasons = append(reasons, *r)
			}
		}
		for _, r := range reasons {
			if (r.Kind != model.HeldDeploy || !live[t.ID][r.Ref]) && (r.Kind != model.HeldDecision || !decided[t.ID]) {
				h.Reasons = append(h.Reasons, r)
			}
		}
		// The machine check of a @prod scenario needs the commit on production.
		if sha := f.waitsForDeploy(t); sha != "" {
			r := model.HeldReason{Kind: model.HeldDeploy, Ref: sha}
			if isLive, known := live[t.ID][sha]; known && !isLive && !t.Passed(&r) && !heldBy(t, sha) {
				h.Reasons = append(h.Reasons, r)
			}
		}
		if h.Review != nil || len(h.Reasons) > 0 {
			out[t.ID] = h
		}
	}
	return out, nil
}

// waitsForDeploy is the reviewed commit of a task whose @prod scenario has not
// passed yet, "" for any other task.
func (f *waitFacts) waitsForDeploy(t *model.Task) string {
	if !t.NeedsProdCheck() {
		return ""
	}
	return f.okAt[t.ID]
}

// heldBy: the task was put on hold by hand for the deploy of this commit.
func heldBy(t *model.Task, sha string) bool {
	return t.HeldBy != nil && t.HeldBy.Kind == model.HeldDeploy && t.HeldBy.Ref == sha
}

func (s *CommentServiceImpl) liveCommits(ctx context.Context, f *waitFacts) (map[bson.ObjectID]map[string]bool, error) {
	ask := map[bson.ObjectID][]string{}
	for _, t := range f.tasks {
		if sha := f.waitsForDeploy(t); sha != "" {
			ask[t.ID] = append(ask[t.ID], sha)
		}
		if r := f.backs[t.ID]; r != nil && r.Kind == model.HeldDeploy {
			ask[t.ID] = append(ask[t.ID], r.Ref)
		}
		if t.HeldBy != nil && t.HeldBy.Kind == model.HeldDeploy {
			ask[t.ID] = append(ask[t.ID], t.HeldBy.Ref)
		}
	}
	if s.commits == nil || len(ask) == 0 {
		return nil, nil
	}
	return s.commits.CommitsLive(ctx, ask)
}

// applyHold puts the task on hold or lifts the hold. A hold put on by hand stays on a done
// task, where it says nothing: iamhero may take the close back. A reopen by update ends it.
func (s *TaskService) applyHold(ctx context.Context, t *model.Task, in *task.UpdateInput, oldStatus string) error {
	switch {
	case in.Hold != nil && in.LiftHold != nil:
		return task.ErrHoldBoth
	case in.Hold != nil:
		return s.putOnHold(ctx, t, in.Hold)
	case in.LiftHold != nil:
		return s.liftHold(ctx, t, *in.LiftHold)
	case t.Status == model.StatusDone:
	case !t.CanBeHeld() || oldStatus == model.StatusDone:
		t.SetHeldBy(nil)
	}
	return nil
}

func (s *TaskService) putOnHold(ctx context.Context, t *model.Task, in *task.HoldInput) error {
	if !t.CanBeHeld() {
		return task.ErrHoldClosed
	}
	until, err := ParseDate(in.Until)
	if err != nil {
		return err
	}
	r := &model.HeldReason{Kind: strings.TrimSpace(in.Kind), Ref: strings.TrimSpace(in.Ref), Text: oneLine(in.Text), Until: until}
	if utf8.RuneCountInString(r.Text) > maxHoldText {
		return task.ErrHoldText
	}
	if r.Kind == "" && agentActs(ctx) { // what it waits for is never read off its words
		return task.ErrHoldNoKind
	}
	now := utc.Now()
	switch r.Kind {
	case "", model.HeldOther:
		r.Kind, r.Ref = model.HeldOther, ""
		if r.Text == "" {
			return task.ErrHoldText
		}
		err = s.tieToDecision(ctx, t, r)
	case model.HeldDecision:
		err = s.tieToDecision(ctx, t, r)
	case model.HeldWindow:
		r.Ref = ""
		if r.Text == "" {
			return task.ErrHoldText
		}
		if until == nil {
			return task.ErrHoldUntil
		}
	case model.HeldDeploy:
		if r.Ref = strings.ToLower(r.Ref); !commitRe.MatchString(r.Ref) {
			return task.ErrHoldCommit
		}
	case model.HeldTask:
		other, err := s.storage.FindByKey(ctx, strings.ToUpper(r.Ref))
		if err != nil || other.ID == t.ID || model.IsClosed(other.Status) {
			return task.ErrHoldTask
		}
		r.Ref, r.TaskID = other.Key, other.ID
	default:
		return task.ErrHoldKind
	}
	if err != nil {
		return err
	}
	if until != nil && !until.After(now) {
		return task.ErrHoldUntil
	}
	t.SetHeldBy(r)
	logHold(ctx, t, false, loggedReason(t, r))
	return nil
}

// liftHold passes every reason that stands now. A new one, such as the next
// question to the owner, holds the task again.
func (s *TaskService) liftHold(ctx context.Context, t *model.Task, line string) error {
	line = oneLine(line)
	if line == "" || utf8.RuneCountInString(line) > maxLiftLine {
		return task.ErrLiftLine
	}
	var reasons []model.HeldReason
	if s.holds != nil {
		// Also those the caller may not see: the hold is the same for everybody.
		held, err := s.holds.Holds(areascope.With(ctx, nil), []*model.Task{t})
		if err != nil {
			return err
		}
		if h := held[t.ID]; h != nil {
			reasons = h.Reasons
		}
	}
	if len(reasons) == 0 {
		return task.ErrLiftNotHeld
	}
	for i := range reasons {
		// The others were put on by hand, and go with HeldBy.
		switch r := &reasons[i]; r.Kind {
		case model.HeldQuestion, model.HeldTask, model.HeldDeploy, model.HeldWindow:
			if !t.Passed(r) && (r.Kind != model.HeldWindow || r.Ref != "") {
				t.HeldPassed = append(t.HeldPassed, r.ID())
			}
		}
	}
	t.SetHeldBy(nil)
	logHold(ctx, t, true, line)
	return nil
}

// loggedReason is the reason for the history, which every reader of the task sees:
// it does not name a task of another project, which some of them may not see.
func loggedReason(t *model.Task, r *model.HeldReason) string {
	project := func(key string) string { return key[:max(strings.LastIndex(key, "-"), 0)] }
	if r.Kind == model.HeldTask && project(r.Ref) != project(t.Key) {
		return "a task of another project"
	}
	return r.Words()
}

func logHold(ctx context.Context, t *model.Task, lifted bool, text string) {
	t.LogHold(model.HeldChange{At: utc.Now(), By: actorName(ctx), ByID: personID(ctx), Lifted: lifted, Text: text})
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
