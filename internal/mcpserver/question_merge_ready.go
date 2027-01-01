package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// notReady is why the owner is not asked to merge the head of p yet, "" when they may be:
// nobody is asked to merge what was not reviewed or not built.
func (s *Server) notReady(ctx context.Context, t *taskmodel.Task, rec *deliverymodel.Delivery, p *deliverymodel.PR) (string, error) {
	said, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return "", fmt.Errorf("read the reviews: %w", err)
	}
	if why := release.OKStands(t.Key, p.HeadSHA, said); why != "" {
		return fmt.Sprintf("no ok stands on its head %.7s (%s): ask once a review said ok", p.HeadSHA, why), nil
	}
	if check, open := p.BuildOpen(); open {
		return unbuilt(check, p), nil
	}
	looked, err := s.looksAt(ctx, t, rec, p)
	if err != nil || !looked {
		return "", err
	}
	return unseen(p), nil
}

// looksAt says whether iamhero judges p itself: elsewhere waiting for a look never ends.
func (s *Server) looksAt(ctx context.Context, t *taskmodel.Task, rec *deliverymodel.Delivery, p *deliverymodel.PR) (bool, error) {
	own := slices.ContainsFunc(rec.OwnPRs(), func(o *deliverymodel.PR) bool { return o.Repo == p.Repo && o.Number == p.Number })
	if p.Base != "" || !own || s.settings == nil {
		return false, nil
	}
	d, err := s.settings.ForProject(ctx, t.ProjectID)
	if err != nil {
		return false, fmt.Errorf("read the project settings: %w", err)
	}
	return d != nil && d.AutoMerge, nil
}

// lookFresh is how old the look may be that a question rests on: a held one is looked at hourly.
const lookFresh = 2 * time.Hour

// unseen is why the last look at the head does not carry a question, "" when it does.
func unseen(p *deliverymodel.PR) string {
	g := p.GateNow()
	if g == nil || !g.BuildKnown && !g.Built || utc.Now().Sub(g.At) > lookFresh {
		return fmt.Sprintf("it is not known yet whether its head %.7s has a build: iamhero looks at it within the hour while the task is in review, ask after that. When the task says why iamhero stopped or that .iamhero/ci.yaml cannot be used, put that right first", p.HeadSHA)
	}
	for _, c := range g.Checks {
		if c.Name == deliverymodel.GateReviews && (c.State == deliverymodel.GateWaits || c.State == deliverymodel.GateHolds) {
			return fmt.Sprintf("the last look did not accept a review of its head %.7s (%s): ask once it did", p.HeadSHA, c.Reason)
		}
	}
	return ""
}

func unbuilt(check string, p *deliverymodel.PR) string {
	if check == "" {
		check = "of its build"
	}
	state := "is not green on"
	switch {
	case p.CI == nil || p.CI.Check != check:
	case p.CI.Passed:
		state = "has passed and iamhero has not confirmed it yet on"
	default:
		state = "failed on"
	}
	return fmt.Sprintf("check %s %s its head %.7s. iamhero starts it after the ok of the head, also under a hold, and the task says why when it cannot: ask once it passed", check, state, p.HeadSHA)
}
