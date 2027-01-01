package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/secretmark"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/utc"
)

const (
	maxJudgeReason = 1000
	maxJudgeText   = 20_000
)

// mayExchange: a hosted session relays its requests here while it runs. A
// hands-on run asks in its terminal; it only reads the rules and records what
// its judge decided, also while the dialog is open.
func mayExchange(r *model.Run, op string) bool {
	if r.Mode == model.ModeHandsOn {
		return (op == proto.ApprovalRules || op == proto.ApprovalJudge) && (r.State == model.RunRunning || r.State == model.RunWaiting)
	}
	return r.KeeperSession && r.State == model.RunRunning
}

// rulesReply names the rules of the run and, when a judge decides the rest,
// the task it is told about. On the bare machine only the deny rules count:
// the owner wrote the others for sessions in a sandbox.
func (s SessionApprovals) rulesReply(ctx context.Context, r *model.Run, project []string) (proto.ApprovalReply, error) {
	rules := r.RulesWith(project)
	if r.Mode == model.ModeHandsOn {
		rules = denyRules(rules)
	}
	out := proto.ApprovalReply{Rules: rules}
	if !r.Judged() {
		return out, nil
	}
	t, err := s.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return proto.ApprovalReply{}, err
	}
	text := taskText(t)
	if cut := []rune(text); len(cut) > maxJudgeText {
		text = string(cut[:maxJudgeText])
	}
	out.Judge = &proto.JudgeTask{Title: t.Title, Text: text, Folder: r.Folder, Branch: taskkey.Branch(r.TaskKey), Repos: r.Repos}
	if len(r.Repos) == 0 && s.Repos != nil {
		if out.Judge.Repos, err = s.Repos(ctx, t.ProjectID); err != nil {
			return proto.ApprovalReply{}, err
		}
	}
	// A runner that was restarted must not judge what the owner already has.
	out.Pending = r.PendingApprovals()
	return out, nil
}

// denyRules keeps the deny rules. One that nobody can read stays as well: what
// comes after it does not count, and that is for the runner to say.
func denyRules(rules []string) []string {
	out := make([]string, 0, len(rules))
	for _, line := range rules {
		if d, _, err := model.ParseApprovalRule(line); err != nil || d == model.Deny {
			out = append(out, line)
		}
	}
	return out
}

func validJudgement(q *proto.ApprovalExchange) bool {
	known := q.Decision == proto.Allow || q.Decision == proto.Deny || q.Decision == proto.Ask
	return len(q.Pending) == 0 && validHandle(q.Handle) && known && q.Tool != "" && len(q.Tool) <= 256 && len(q.Model) <= 100 && q.Reason != "" && len(q.Reason) <= maxJudgeReason
}

// settleByJudge records the decision before the runner applies it. A hosted
// session has a card for what is left to the owner, so only a hands-on run
// records an "ask".
func (s SessionApprovals) settleByJudge(ctx context.Context, r *model.Run, q *proto.ApprovalExchange) error {
	switch {
	case !r.Judged():
		return errx.Conflict("no judge decides for this run")
	case q.Decision == proto.Allow && q.Tool == model.QuestionTool, q.Decision == proto.Ask && r.Mode != model.ModeHandsOn:
		return errx.Conflict("only the owner answers this")
	}
	rec := &model.ApprovalRecord{
		Handle: q.Handle, Tool: q.Tool, Decision: q.Decision, Via: model.ApprovedByJudge, ActorID: r.RunnerID.Hex(), At: utc.Now(),
		Rule: secretmark.Mask(model.JudgeNote(q.Model, q.Reason), r.SecretMarks),
	}
	won, err := s.Store.Judged(ctx, r, rec)
	if err != nil {
		return err
	}
	if won {
		s.recorded(ctx, r, rec)
		return nil
	}
	fresh, err := s.Runs.Get(ctx, r.TenantID, r.ID)
	if err != nil {
		return err
	}
	// A lost reply is repeated with the same handle: the same answer again.
	if old := fresh.SettledApproval(q.Handle); old != nil && old.Via == model.ApprovedByJudge && old.Decision == q.Decision {
		return nil
	}
	return errx.Conflict("request already with a person")
}
