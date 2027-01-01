package tierlabel

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/delivery"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

const (
	prefix  = delivery.TierLabelPrefix
	unknown = prefix + "unknown"
)

// colors of the labels; a name of a project's own gets one by its hash.
var colors = []string{"1d76db", "0e8a16", "5319e7", "b60205", "d93f0b", "006b75", "fbca04", "c5def5"}

func colorOf(label string) string {
	if label == unknown {
		return "cccccc"
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(label)) // a hash never fails to write
	return colors[h.Sum32()%uint32(len(colors))]
}

// Activity makes the labels what the task says now. It takes no value from who
// asked for it, so a late or repeated request cannot bring an old tier back.
type Activity struct {
	Tasks   Tasks
	Tiers   Tiers
	Records Records
	GitHub  GitHub
	Looks   delivery.LabelLooks // wakes the writer of a pull request that several tasks share
	Log     *zap.Logger
}

// Sync labels every open pull request of the task. One that fails does not stop the others.
func (a *Activity) Sync(ctx context.Context, in Input) error {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return nil // nothing that another try would change
	}
	ctx = tenant.Set(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, id)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	var failed []error
	for _, pr := range pullRequests(rec) {
		if err = a.syncPR(ctx, in.TenantID, rec, pr); err != nil {
			failed = append(failed, fmt.Errorf("label PR #%d of %s: %w", pr.number, rec.TaskKey, err))
		}
	}
	return errors.Join(failed...)
}

func (a *Activity) label(ctx context.Context, tenantID string, projects []bson.ObjectID, t *taskmodel.Task, pr pullRequest, want []string) error {
	repo, err := a.open(ctx, tenantID, projects, pr.repo)
	if err != nil || repo == nil {
		return err
	}
	open, on, err := repo.PullLabels(ctx, pr.number)
	if err != nil {
		return fmt.Errorf("read it: %w", err)
	}
	if !open {
		return nil
	}
	has := func(in []string, label string) bool {
		return slices.ContainsFunc(in, func(l string) bool { return strings.EqualFold(l, label) })
	}
	for _, label := range want {
		if has(on, label) {
			continue
		}
		if err = repo.MakeLabel(ctx, label, colorOf(label)); err != nil {
			return fmt.Errorf("create the label %s: %w", label, err)
		}
		if err = a.change(ctx, t, pr.number, label, repo.Label); err != nil {
			return err
		}
	}
	for _, label := range on {
		if strings.HasPrefix(strings.ToLower(label), prefix) && !has(want, label) {
			if err = a.change(ctx, t, pr.number, label, repo.Unlabel); err != nil {
				return err
			}
		}
	}
	return nil
}

// open opens the repo as the first project that may: access is lent project by project.
func (a *Activity) open(ctx context.Context, tenantID string, projects []bson.ObjectID, name string) (Repo, error) {
	for _, id := range projects {
		repo, err := a.GitHub.Open(ctx, tenantID, id, name)
		if errors.Is(err, automerge.ErrNoAccess) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("open the repo: %w", err)
		}
		return repo, nil
	}
	return nil, nil
}

// change puts a label on or takes it off. A refusal stays one, so it is only logged.
func (a *Activity) change(ctx context.Context, t *taskmodel.Task, number int, label string, do func(context.Context, int, string) error) error {
	err := do(ctx, number, label)
	if errors.Is(err, automerge.ErrLabelRefused) {
		logctx.L(ctx, a.Log).Warn("tierlabel: GitHub refused a label", zap.String("task", t.Key), zap.Int("pr", number), zap.String("label", label), zap.Error(err))
		return nil
	}
	if err != nil {
		return fmt.Errorf("change the label %s: %w", label, err)
	}
	return nil
}
