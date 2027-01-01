package mcpserver

import (
	"context"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// reviewerTools is everything a run that reviews an epic, or a commit of a task,
// may call: it reads the epic and its subtasks and gives verdicts. What changes work is not here.
var reviewerTools = map[string]bool{toolGuide: true, "get_task": true, "review_history": true, toolReviewTask: true}

// answererTools is the same for a run that answers a decision comment.
var answererTools = map[string]bool{toolGuide: true, "get_task": true, "review_history": true, toolCommentTask: true}

// readerTools is the same for a run that reads a task before anybody works on it.
var readerTools = map[string]bool{toolGuide: true, "get_task": true, "review_history": true, toolAnswerReading: true}

// toolsOf are the tools of a run that reviews or answers.
func toolsOf(tok *model.Token) map[string]bool {
	if tok.Answers {
		return answererTools
	}
	if tok.Reads {
		return readerTools
	}
	return reviewerTools
}

// answersDecision reports whether the caller may comment although its key does
// not write: the gate has checked the task and the type.
func answersDecision(ctx context.Context) bool {
	tok := tokenhandlers.TokenFromContext(ctx)
	return tok != nil && tok.IsReviewer() && tok.Answers
}

const (
	toolCommentTask = "comment_task"
	toolReviewTask  = "review_task"
	toolGuide       = "guide"

	toolAnswerReading = "answer_reading"
)

// reviewerGate is runGate for a run that reviews an epic. It gives verdicts only
// on the subtasks named when the run was made.
func reviewerGate(ctx context.Context, tok *model.Token, tool string, in any, parentOf TaskParent) error {
	if !toolsOf(tok)[tool] {
		return errRunScope("call " + tool)
	}
	if tool == toolGuide {
		return nil
	}
	args, err := toolArgs(in)
	if err != nil {
		return errRunScope("call " + tool)
	}
	key, _ := args[fieldTaskKey].(string)
	if tool == toolCommentTask {
		if kind, _ := args["type"].(string); kind != taskmodel.CommentDecision || !strings.EqualFold(key, tok.TaskKey) {
			return errRunScope("comment anything but a decision on " + tok.TaskKey)
		}
		return nil
	}
	if tool == toolAnswerReading {
		if !strings.EqualFold(key, tok.TaskKey) {
			return errRunScope("answer for a task other than " + tok.TaskKey)
		}
		return nil
	}
	if tool == toolReviewTask {
		if !slices.ContainsFunc(tok.ReviewKeys, func(k string) bool { return strings.EqualFold(k, key) }) {
			return errRunScope("review " + key + " (only " + strings.Join(tok.ReviewKeys, ", ") + ")")
		}
		return nil
	}
	return checkRunTask(ctx, tok, key, parentOf)
}

// reviewRun makes the caller the session of its run when the run reviews an epic
// or a commit:
// the token belongs to that one session, so nothing it says about itself counts.
func reviewRun(ctx context.Context) (context.Context, bool) {
	tok := tokenhandlers.TokenFromContext(ctx)
	if tok == nil || !tok.IsReviewer() {
		return ctx, false
	}
	if tok.ReviewSession != "" {
		return asSession(ctx, tok.ReviewSession), true
	}
	if id, err := bson.ObjectIDFromHex(tok.RunID); err == nil && tok.ReviewID != "" {
		return asSession(ctx, runnermodel.CommitReviewer(id)), true
	}
	return asSession(ctx, "run-"+tok.RunID), true
}
