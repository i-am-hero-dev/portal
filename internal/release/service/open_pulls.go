package service

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
)

// OpenPulls lists the open pull requests of a project, each once, with why it
// waits. One that several tasks name is listed with the task of its branch.
func (s *Service) OpenPulls(ctx context.Context, projectID bson.ObjectID) ([]release.Pull, error) {
	recs, err := s.cfg.Deliveries.WithOpenPRs(ctx, projectID)
	if err != nil || len(recs) == 0 {
		return nil, err
	}
	all, err := s.judged(ctx, recs)
	if err != nil {
		return nil, err
	}
	var out []release.Pull
	at := map[string]int{}
	for i := range all {
		p := all[i]
		name := strings.ToLower(p.Repo) + "#" + strconv.Itoa(p.Number)
		if have, ok := at[name]; !ok {
			at[name] = len(out)
			out = append(out, p)
		} else if !out[have].OfTask(out[have].TaskKey) && p.OfTask(p.TaskKey) {
			out[have] = p
		}
	}
	return out, nil
}

// PullsOf are the open pull requests of one task's record.
func (s *Service) PullsOf(ctx context.Context, rec *deliverymodel.Delivery) ([]release.Pull, error) {
	if rec == nil || !slices.ContainsFunc(rec.PRs, func(p deliverymodel.PR) bool { return p.State == deliverymodel.PROpen }) {
		return nil, nil
	}
	return s.judged(ctx, []deliverymodel.Delivery{*rec})
}

func (s *Service) judged(ctx context.Context, recs []deliverymodel.Delivery) ([]release.Pull, error) {
	ids, keyOf := make([]bson.ObjectID, 0, len(recs)), map[bson.ObjectID]string{}
	for i := range recs {
		ids, keyOf[recs[i].TaskID] = append(ids, recs[i].TaskID), recs[i].TaskKey
	}
	found, err := s.cfg.Verdicts.Verdicts(ctx, ids)
	if err != nil {
		return nil, err
	}
	said := map[bson.ObjectID][]release.Verdict{}
	for _, c := range found {
		said[c.TaskID] = append(said[c.TaskID], release.VerdictOf(keyOf[c.TaskID], c))
	}
	var out []release.Pull
	for i := range recs {
		out = append(out, release.Pulls(&recs[i], said[recs[i].TaskID])...)
	}
	return out, nil
}
