package service

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// AskBuild keeps a wish of the owner or of the project manager to have the build of a head run once more; the auto-merge
// reads GitHub and starts it. The caller checks that the head has an ok.
func (s *Service) AskBuild(ctx context.Context, projectID bson.ObjectID, repo string, number int, sha string) error {
	recs, repo, err := s.openPR(ctx, projectID, repo, number)
	if err != nil {
		return err
	}
	pr := recs[0].FindPR(repo, number)
	if pr == nil || pr.State != model.PROpen || pr.HeadSHA != sha {
		return errx.Conflict("the pull request has another commit now: look at it again")
	}
	check, red := pr.BuildCheck()
	if !red {
		return errx.Conflict("the build of this commit did not end red or cancelled")
	}
	builds := model.Builds(recs, repo, number, sha)
	if b := model.BuildInFlight(builds, s.now()); b != nil && b.State == model.BuildRunning {
		return errx.Conflict("a build of this commit is running")
	} else if b != nil {
		return errx.Conflict("a build of this commit was asked for: waiting for its run")
	}
	if model.BuiltGreen(builds, check) {
		return errx.Conflict("the build of this commit ended green")
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	b := &model.HandBuild{ID: bson.NewObjectID(), Repo: strings.ToLower(repo), Number: number, SHA: sha,
		ByID: who.ID, At: s.now(), State: model.BuildAsked}
	if who.Type != actor.TypeUser {
		b.Asker = cmp.Or(who.Name, who.ID)
	}
	others := model.Builds(recs[1:], repo, number, sha)
	var refused error
	d, saved, err := delivery.Change(ctx, s.cfg.Storage, &recs[0], s.timed(func(d *model.Delivery) bool { // it runs again after another write
		refused = d.AddBuild(b, others)
		return refused == nil
	}))
	switch {
	case err != nil:
		return err
	case errors.Is(refused, model.ErrBuildAsked), errors.Is(refused, model.ErrBuildsUsed):
		return errx.Conflict(refused.Error())
	case refused != nil:
		return refused
	}
	logctx.L(ctx, s.cfg.Logger).Info("delivery: build asked for", zap.String("repo", repo), zap.Int("number", number), zap.String("by", b.ByID))
	if saved { // the auto-merge is woken by this event, so the request waits for no Temporal
		s.announceAs(ctx, d, map[string]string{"taskID": d.TaskID.Hex(), delivery.BuildAskedKey: "true"})
	}
	return nil
}
