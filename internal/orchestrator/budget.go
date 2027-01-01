package orchestrator

import "iamhero.dev/internal/orchestrator/model"

// warnShare is the part of a day budget at which the owner is warned.
const warnShare = 0.8

// Budget is one of the two limits of the day, with what counts against it.
type Budget struct {
	// Reviews: it is the limit of the reviews that iamhero starts.
	Reviews  bool
	LimitUSD float64
	Spent    model.Spent
}

// Used: nothing that counts against it may start until the next day.
func (b *Budget) Used() bool { return b.Spent.USD >= b.LimitUSD }

// Notice is what the owner has to be told of the budget now, "" for nothing.
func (b *Budget) Notice() model.Notice {
	switch near := b.Spent.USD >= warnShare*b.LimitUSD; {
	case b.Reviews && b.Used():
		return model.NoticeReviewsStopped
	case b.Reviews && near:
		return model.NoticeReviewsNear
	case b.Used():
		return model.NoticeStopped
	case near:
		return model.NoticeNear
	}
	return ""
}

// Daily is the limit of the orchestrator and the runs it starts. The reviews
// count against it as well until they have a limit of their own.
func (s *State) Daily() *Budget {
	b := &Budget{LimitUSD: s.Settings.DailyUSD, Spent: s.Today}
	if s.Settings.ReviewUSD != nil {
		b.Spent = s.Work
	}
	return b
}

// ReviewBudget is the limit of the reviews, nil when they have none of their own.
func (s *State) ReviewBudget() *Budget {
	if s.Settings.ReviewUSD == nil {
		return nil
	}
	return &Budget{Reviews: true, LimitUSD: *s.Settings.ReviewUSD, Spent: s.Reviews}
}
