package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
)

const maxHoldReason = 300

// HoldPR keeps iamhero from merging an open pull request of the project, whatever
// is pushed to it, until somebody clears the hold. A person can still merge it on
// GitHub. repo may be "" when only one repo has such a number.
func (s *Service) HoldPR(ctx context.Context, projectID bson.ObjectID, repo string, number int, reason string) (*model.PR, error) {
	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" || utf8.RuneCountInString(reason) > maxHoldReason {
		return nil, errx.Validation("say why, in up to 300 characters")
	}
	recs, repo, err := s.openPR(ctx, projectID, repo, number)
	if err != nil {
		return nil, err
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	h := &model.PRHold{ID: bson.NewObjectID(), Reason: reason, ByID: who.ID, ByName: who.Name, ByType: who.Type, At: s.now()}
	// Both are of the last run of the function: it runs again when somebody else
	// saved the record, such as a merge that began meanwhile.
	var refused error
	var held *model.PR
	err = s.change(ctx, &recs[0], func(d *model.Delivery) bool { // the record that the merge reads
		held = nil
		why := d.HoldPR(repo, number, h)
		pr := d.FindPR(repo, number)
		refused = notHeld(why, pr)
		if pr != nil && !errors.Is(why, model.ErrNotOurs) {
			p := *pr
			held = &p
		}
		return refused == nil
	})
	if err != nil {
		return nil, err
	}
	if refused == nil {
		logctx.L(ctx, s.cfg.Logger).Info("delivery: pull request on hold", zap.String("repo", repo), zap.Int("number", number), zap.String("by", who.ID))
	}
	if held != nil { // also when it was on hold already: a copy may have missed that
		s.copyHolds(ctx, recs[1:], held)
	}
	if refused != nil {
		return nil, refused
	}
	return held, nil
}

// openPR finds the records of the open pull request, first the one of the task
// that its branch is named after: iamhero merges it as that task's work.
func (s *Service) openPR(ctx context.Context, projectID bson.ObjectID, repo string, number int) ([]model.Delivery, string, error) {
	recs, err := s.cfg.Storage.WithPR(ctx, projectID, number)
	if err != nil {
		return nil, "", err
	}
	var repos []string
	for i := range recs {
		for j := range recs[i].PRs {
			p := &recs[i].PRs[j]
			name := strings.ToLower(p.Repo)
			if p.Number == number && p.State == model.PROpen && (repo == "" || strings.EqualFold(repo, name)) && !slices.Contains(repos, name) {
				repos = append(repos, name)
			}
		}
	}
	switch len(repos) {
	case 0:
		return nil, "", delivery.ErrNoOpenPR
	case 1:
	default:
		return nil, "", errx.Validation("several repos have an open pull request with this number, say which: " + strings.Join(repos, ", "))
	}
	return ownFirst(recs, repos[0], number), repos[0], nil
}

// recordsOfPR are the records of the project that show the pull request, first the
// one of the task that its branch is named after.
func (s *Service) recordsOfPR(ctx context.Context, projectID bson.ObjectID, repo string, number int) ([]model.Delivery, error) {
	recs, err := s.cfg.Storage.WithPR(ctx, projectID, number)
	if err != nil {
		return nil, err
	}
	return ownFirst(recs, repo, number), nil
}

func ownFirst(recs []model.Delivery, repo string, number int) []model.Delivery {
	recs = slices.DeleteFunc(recs, func(d model.Delivery) bool { return d.FindPR(repo, number) == nil })
	slices.SortStableFunc(recs, func(a, b model.Delivery) int { return rank(&a, repo, number) - rank(&b, repo, number) })
	return recs
}

func rank(d *model.Delivery, repo string, number int) int {
	if d.FindPR(repo, number).OfTask(d.TaskKey) {
		return 0
	}
	return 1
}

// notHeld is what to answer when a hold on pr was refused, nil when it was not. A hold has
// nothing to stop where iamhero does not merge the pull request as the work of the record's
// task. So the record of one task decides about every hold of it, whoever else tracks it.
func notHeld(why error, pr *model.PR) error {
	switch {
	case why == nil:
		return nil
	case errors.Is(why, model.ErrOnHold):
		return delivery.ErrOnHold
	case errors.Is(why, model.ErrMerging):
		return delivery.ErrMerging
	case !errors.Is(why, model.ErrNotOurs):
		return delivery.ErrNoOpenPR
	}
	key, agents := pr.AgentTask()
	if !agents {
		return errx.Validation("iamhero does not merge this pull request, so there is nothing to put on hold: its branch is not named " + taskkey.Branch("") + "<task key>, a person merges it on GitHub")
	}
	return errx.Validation("iamhero merges this pull request as the work of " + key + ": put it on hold in the project of that task")
}
