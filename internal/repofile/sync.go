package repofile

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Read is a file as GitHub has it.
type Read struct {
	SHA  string // the whole commit id
	Blob string // git's id of the content
	Data []byte
}

// GitHub reads one file at a commit. A Refusal is final; any other error may
// pass, and is tried again.
type GitHub interface {
	ReadAt(ctx context.Context, use *ghinstall.Use, repo, sha, path string) (*Read, error)
}

// Tasks loads the task whose links are read.
type Tasks interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error)
}

// Files is the stored state that a sync changes.
type Files interface {
	List(ctx context.Context, taskID bson.ObjectID) ([]*File, error)
	Has(ctx context.Context, blob string) (bool, error)
	Save(ctx context.Context, f *File, data []byte) error
	Keep(ctx context.Context, taskID bson.ObjectID, links []string) error
	TaskIDs(ctx context.Context) ([]bson.ObjectID, error)
}

// Activity brings the stored files of a task in line with its links.
type Activity struct {
	GitHub GitHub
	Tasks  Tasks
	Files  Files
	// Repos lists the confirmed repos of a project (lower-case owner/name).
	// Only these are read: otherwise a key that is limited to one project could
	// fetch any file the App can see by linking it.
	Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	// CheckPlan refuses bytes over the plan's storage cap.
	CheckPlan func(ctx context.Context, size int64) error
	// Changed refreshes the open pages of the task.
	Changed func(tenantID, taskID string)
	Log     *zap.Logger
}

// Sync reads the linked files that have no answer yet and drops those that are
// no longer linked. It can be repeated: a file with an answer is left alone.
// Its error carries the links that failed, for GiveUp. Without a task it drops
// the files of every deleted task of the tenant.
func (a *Activity) Sync(ctx context.Context, in Input) error {
	if in.TaskID == "" && in.TenantID != "" {
		return a.sweep(tenant.Set(ctx, in.TenantID))
	}
	return a.each(ctx, in, func(ctx context.Context, t *model.Task, l *model.Link, f model.RepoFile) (*File, []byte, error) {
		return a.read(ctx, t, l, f)
	})
}

// GiveUp answers what Sync could not after all its tries, so the page does not
// say "being read" for ever. Only the links that were tried are answered: one
// that was added meanwhile gets its own tries.
func (a *Activity) GiveUp(ctx context.Context, in Input) error {
	if in.TaskID == "" {
		return nil
	}
	return a.each(ctx, in, func(_ context.Context, _ *model.Task, _ *model.Link, f model.RepoFile) (*File, []byte, error) {
		if len(in.Links) > 0 && !slices.Contains(in.Links, f.Key()) {
			return nil, nil, errSkip
		}
		return nil, nil, Refuse("GitHub did not answer. Add the link again to retry")
	})
}

// errLate has the sync tried again, for the links that came during it.
var errLate = errors.New("links were added during the read")

// errSkip leaves a link without an answer.
var errSkip = errors.New("not this link")

type reader func(ctx context.Context, t *model.Task, l *model.Link, f model.RepoFile) (*File, []byte, error)

// each settles every link without an answer by read. One link that fails does
// not hold up the others.
func (a *Activity) each(ctx context.Context, in Input, read reader) error {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("bad input", "BadInput", err)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	t, err := a.Tasks.FindByID(ctx, id)
	if errors.Is(err, task.ErrTaskNotFound) {
		return a.Files.Keep(ctx, id, nil)
	}
	if err != nil {
		return fmt.Errorf("load the task: %w", err)
	}
	if err = a.Files.Keep(ctx, id, model.FileKeys(t.Links)); err != nil {
		return err
	}
	stored, err := a.Files.List(ctx, id)
	if err != nil {
		return err
	}
	answered := make([]string, 0, len(stored))
	for _, f := range stored {
		if !f.NotStarted {
			answered = append(answered, f.Link)
		}
	}
	var failed []error
	var links []string
	changed := false
	for i := range t.Links {
		link := &t.Links[i]
		f, ok := link.RepoFile()
		if !ok || slices.Contains(answered, f.Key()) {
			continue
		}
		answered = append(answered, f.Key())
		err := a.settle(ctx, t, link, f, read)
		if errors.Is(err, errSkip) {
			continue
		}
		if err != nil {
			failed, links = append(failed, err), append(links, f.Key())
			continue
		}
		changed = true
	}
	if changed {
		gone, late, err := keepLinked(ctx, a.Tasks, a.Files, id)
		if gone {
			return err
		}
		if err == nil && len(late) > 0 {
			err = errLate
		}
		if err != nil {
			failed, links = append(failed, err), append(links, late...)
		}
		if a.Changed != nil {
			a.Changed(in.TenantID, in.TaskID)
		}
	}
	return retryLater(errors.Join(failed...), links)
}

// settle stores the file, or why it cannot be read.
func (a *Activity) settle(ctx context.Context, t *model.Task, l *model.Link, f model.RepoFile, read reader) error {
	file, data, err := read(ctx, t, l, f)
	var no *Refusal
	switch {
	case errors.As(err, &no):
		file, data = &File{SHA: f.SHA, Problem: no.Reason}, nil
		logctx.L(ctx, a.Log).Info("linked repo file not read", zap.String("task", t.Key), zap.String("reason", no.Reason))
	case errors.Is(err, errSkip):
		return err
	case err != nil:
		logctx.L(ctx, a.Log).Warn("read linked repo file", zap.String("task", t.Key), zap.Error(err))
		return err
	}
	file.TaskID, file.Link, file.Repo, file.Path, file.ReadAt = t.ID, f.Key(), f.Repo, f.Path, utc.Now()
	return a.Files.Save(ctx, file, data)
}

// read gets one file from GitHub for the person who linked it.
func (a *Activity) read(ctx context.Context, t *model.Task, l *model.Link, f model.RepoFile) (*File, []byte, error) {
	repos, err := a.Repos(ctx, t.ProjectID)
	if err != nil {
		return nil, nil, fmt.Errorf("repos of the project: %w", err)
	}
	if !slices.Contains(repos, strings.ToLower(f.Repo)) {
		return nil, nil, Refuse("this repo is not connected to the project. Add it on the project page, then add the link again")
	}
	use := &ghinstall.Use{TenantID: t.TenantID, PersonID: l.ByPerson, ProjectID: t.ProjectID}
	got, err := a.GitHub.ReadAt(ctx, use, f.Repo, f.SHA, f.Path)
	if err != nil {
		return nil, nil, err
	}
	if len(got.Data) > MaxSize {
		return nil, nil, Refuse(TooBig)
	}
	if err = a.checkPlan(ctx, got); err != nil {
		return nil, nil, err
	}
	file, err := describe(f, got)
	if err != nil {
		return nil, nil, err
	}
	return file, got.Data, nil
}

// TooBig is the reason for a file over MaxSize.
const TooBig = "the file is larger than 5 MB"

// checkPlan counts only bytes that are not stored yet.
func (a *Activity) checkPlan(ctx context.Context, got *Read) error {
	if a.CheckPlan == nil {
		return nil
	}
	known, err := a.Files.Has(ctx, got.Blob)
	if err != nil || known {
		return err
	}
	err = a.CheckPlan(ctx, int64(len(got.Data)))
	if err != nil && errx.HTTPStatus(err) == http.StatusForbidden {
		return Refuse(err.Error())
	}
	return err
}

// retryLater names the links that failed and keeps the wait that GitHub's rate
// limit asked for.
func retryLater(err error, links []string) error {
	if err == nil {
		return nil
	}
	opts := temporal.ApplicationErrorOptions{Cause: err, Details: []any{links}}
	var limited interface{ RetryAfter() time.Duration }
	if errors.As(err, &limited) {
		opts.NextRetryDelay = limited.RetryAfter()
	}
	return temporal.NewApplicationErrorWithOptions("linked repo files not read", "NotRead", opts)
}
