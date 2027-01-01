package publish

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// answerTries is how often a question that is still open is looked at again: the
// workflow starts just before the answer is stored.
const answerTries = 5

// End is how a publication ended.
type End struct {
	Run    *Run
	Tagged bool
	Out    bool
	Why    string
}

// permitted is the task with the question the owner accepted.
type permitted struct {
	task  *taskmodel.Task
	ask   *taskmodel.Publish
	lib   Library
	check *Check
	where Where
}

func (a *Activity) load(ctx context.Context, in Input) (context.Context, *taskmodel.Task, *taskmodel.Question, error) {
	if in.TenantID == "" {
		return ctx, nil, nil, temporal.NewNonRetryableApplicationError("no tenant", refused, nil)
	}
	ctx = actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: "publish", Type: actor.TypeSystem, Name: "release of a library"})
	t, err := a.Tasks.GetByID(ctx, in.TaskID)
	if err != nil {
		return ctx, nil, nil, fmt.Errorf("load task: %w", err)
	}
	q := t.Question(in.QuestionID)
	if q == nil || q.Publish == nil {
		return ctx, nil, nil, temporal.NewNonRetryableApplicationError("the question asks to publish nothing", refused, nil)
	}
	return ctx, t, q, nil
}

// permit reads the owner's yes and the reviews anew. Nil without an error: the
// owner has not accepted.
func (a *Activity) permit(ctx context.Context, in Input) (context.Context, *permitted, error) {
	ctx, t, q, err := a.load(ctx, in)
	if err != nil || !q.MayPublish() {
		return ctx, nil, err
	}
	if err = allowed(ctx, a.Libraries, a.Verdicts, t, q.Publish); err != nil {
		return ctx, nil, final(err)
	}
	if in.Yes == "" { // started by an older hub: no run could be told from another
		return ctx, nil, temporal.NewNonRetryableApplicationError("iamhero was updated while this ran; ask again", refused, nil)
	}
	lib, _ := find(a.Libraries, q.Publish.Repo)
	return ctx, &permitted{
		task: t, ask: q.Publish, lib: lib, where: Where{TenantID: in.TenantID, ProjectID: t.ProjectID},
		check: &Check{Ask: t.Key + " " + q.ID, Version: q.Publish.Version, SHA: q.Publish.SHA, ID: in.Yes},
	}, nil
}

// final marks an error that says what is wrong as one that no retry mends.
func final(err error) error {
	var e *errx.Error
	if !errors.As(err, &e) {
		return err
	}
	switch e.Kind() {
	case errx.KindValidation, errx.KindForbidden, errx.KindConflict:
		return temporal.NewNonRetryableApplicationError(err.Error(), refused, nil)
	}
	return err
}

// must is permit for the steps after the first: without the yes they fail.
func (a *Activity) must(ctx context.Context, in Input) (context.Context, *permitted, error) {
	ctx, p, err := a.permit(ctx, in)
	if err == nil && p == nil {
		err = temporal.NewNonRetryableApplicationError("the owner has not accepted the question", refused, nil)
	}
	return ctx, p, err
}

// StartCheck starts the check. Nil without an error: the owner's yes was not stored.
func (a *Activity) StartCheck(ctx context.Context, in Input) (*taskmodel.Publish, error) {
	attempt := activity.GetInfo(ctx).Attempt
	ctx, p, err := a.permit(ctx, in)
	if err != nil {
		return nil, err
	}
	if p == nil {
		if attempt < answerTries {
			return nil, errors.New("the answer is not stored yet")
		}
		logctx.L(ctx, a.Log).Info("nothing published: the question was not accepted", zap.String("question", in.QuestionID))
		return nil, nil
	}
	return p.ask, final(a.GitHub.StartCheck(ctx, p.where, p.lib, p.check))
}

// ReadCheck returns the run of the check, nil when GitHub does not show it yet.
func (a *Activity) ReadCheck(ctx context.Context, in Input) (*Run, error) {
	ctx, p, err := a.must(ctx, in)
	if err != nil {
		return nil, err
	}
	return a.GitHub.CheckRun(ctx, p.where, p.lib, p.check)
}

// Tag puts the version on the reviewed commit. It reads the run once more: the tag
// never rests on what the workflow remembers.
func (a *Activity) Tag(ctx context.Context, in Input) error {
	ctx, p, err := a.must(ctx, in)
	if err != nil {
		return err
	}
	run, err := a.GitHub.CheckRun(ctx, p.where, p.lib, p.check)
	if err != nil {
		return err
	}
	if run == nil || !run.Done || !run.OK {
		return temporal.NewNonRetryableApplicationError("the check of this commit is not green any more", refused, nil)
	}
	if err = a.GitHub.TagVersion(ctx, p.where, p.ask); err != nil {
		return final(err)
	}
	logctx.L(ctx, a.Log).Info("library version tagged", zap.String("repo", p.ask.Repo), zap.String("version", p.ask.Version), zap.String("commit", p.ask.SHA))
	return nil
}

// IsOut reports whether the library's workflow made the release.
func (a *Activity) IsOut(ctx context.Context, in Input) (bool, error) {
	ctx, t, q, err := a.load(ctx, in)
	if err != nil {
		return false, err
	}
	return a.GitHub.Published(ctx, Where{TenantID: in.TenantID, ProjectID: t.ProjectID}, q.Publish)
}

// Tell writes the end on the task, once however often it is tried.
func (a *Activity) Tell(ctx context.Context, in Input, end *End) error {
	ctx, _, q, err := a.load(ctx, in)
	if err != nil {
		return err
	}
	kind := taskmodel.CommentBlocker
	if end.Out {
		kind = taskmodel.CommentProgress
	}
	err = a.Tasks.Comment(ctx, in.endID(), in.TaskID, text(q, end), kind)
	if errors.Is(err, task.ErrCommentExists) {
		return nil // an earlier try stored it and its answer was lost
	}
	return err
}

func text(q *taskmodel.Question, end *End) string {
	p := q.Publish
	name := fmt.Sprintf("%s of %s", p.Version, p.Repo)
	var b strings.Builder
	switch {
	case end.Out:
		fmt.Fprintf(&b, "**Published: %s.** iamhero put the tag on `%s` after your yes to %s. [The release](https://github.com/%s/releases/tag/%s).", name, p.SHA[:12], q.ID, p.Repo, p.Version)
	case end.Tagged:
		fmt.Fprintf(&b, "**The tag is there, the release is not confirmed: %s.** %s Look at [the runs there](https://github.com/%s/actions). A tag that is public is not moved: mend it with the next version.", name, end.Why, p.Repo)
	default:
		fmt.Fprintf(&b, "**Not published: %s.** %s Nothing was tagged. After the fix ask again with a new question.", name, end.Why)
	}
	if end.Run != nil && end.Run.URL != "" {
		fmt.Fprintf(&b, " [The leak check](%s).", end.Run.URL)
	}
	return b.String()
}
