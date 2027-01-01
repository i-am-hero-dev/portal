package service

import (
	"context"
	"slices"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// ChangedForFiling says why the epic is not as the round saw it, "" when it is, for the
// filing of the round's findings. It is Stale with one exception that stays here: the
// subtasks that the filing wrote itself (their finding key is one of the round's) are no
// change while nobody moved them. What Stale says to a runner is not changed by it.
//
// Moves are compared before cancelled subtasks are left out, and every subtask of the
// frozen contract stays in the comparison: one that was cancelled since is a change.
func (s *Results) ChangedForFiling(ctx context.Context, r *model.Round) (string, error) {
	epic, subs, now, err := s.Epics.read(ctx, r.EpicID)
	if err != nil {
		return "", err
	}
	// A cancelled epic gets no new work: its subtasks would be taken by agents, its
	// questions closed as moot.
	if epic.Status == taskmodel.StatusCancelled {
		return "the epic is cancelled", nil
	}
	if !sameItems(now.Items, r.Contract.Items) {
		return "the contract of the epic changed after the round", nil
	}
	if why := childrenChanged(r, subs); why != "" {
		return why, nil
	}
	last, err := lastLanded(ctx, s.Merged, append([]*taskmodel.Task{epic}, model.Counted(subs)...), r.Repo)
	if err != nil || last == "" || last == r.SHA {
		return "", err
	}
	return "a newer commit of the epic, " + last + ", landed after the round, which is about " + r.SHA, nil
}

func sameItems(a, b []model.Item) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(it model.Item) bool { return !slices.Contains(b, it) })
}

// reopened: the one move since the round is the reopen by its own filing.
func reopened(r *model.Round, s *taskmodel.Task, moves int) bool {
	m := s.QAReopenedBy(r.ID)
	return m != nil && m.Moves == moves && s.Round() == moves+1
}

// childrenChanged compares the subtasks now, the cancelled ones included, with those the
// round froze.
func childrenChanged(r *model.Round, subs []*taskmodel.Task) string {
	byKey := make(map[string]*taskmodel.Task, len(subs))
	for _, s := range subs {
		byKey[s.Key] = s
	}
	for _, c := range r.Contract.Children {
		s, ok := byKey[c.Key]
		switch {
		case !ok:
			return "the subtask " + c.Key + " of the round was deleted"
		case s.Status == taskmodel.StatusCancelled:
			return "the subtask " + c.Key + " of the round was cancelled"
		case s.Round() != c.Moves && !reopened(r, s, c.Moves):
			return "the subtask " + c.Key + " moved after the round"
		}
		delete(byKey, c.Key)
	}
	for key, s := range byKey {
		own := s.Finding != "" && (r.Found(s.Finding) || s.FindingRound != nil && *s.FindingRound == r.ID)
		switch {
		case own && s.Round() > 0:
			return "the subtask " + key + " that the filing wrote was moved"
		case !own && s.Status != taskmodel.StatusCancelled:
			return "a new subtask " + key + " was added after the round"
		}
	}
	return ""
}
