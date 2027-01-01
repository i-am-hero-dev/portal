package mcpserver

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	pacemodel "iamhero.dev/internal/pace/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// Paces reads the newest stored count of a project's pace, nil when there is none yet.
type Paces interface {
	Newest(ctx context.Context, projectID bson.ObjectID) (*pacemodel.Row, error)
}

// ProjectPaceOut is how the project is doing, as it was counted last.
type ProjectPaceOut struct {
	// CountedAt is RFC3339: this week ends there.
	CountedAt string `json:"counted_at,omitempty"`
	// Stale: the count is over 36 hours old and says nothing about today.
	Stale      bool           `json:"stale,omitempty"`
	ThisWeek   *PaceWeekOut   `json:"this_week,omitempty"`
	WeekBefore *PaceWeekOut   `json:"week_before,omitempty"`
	Limits     *PaceLimitsOut `json:"limits,omitempty"`
	// Problem: there are no numbers, and why.
	Problem string `json:"problem,omitempty"`
}

// PaceLimitsOut are the project's limits; a number is over only when it is higher.
type PaceLimitsOut struct {
	RepairsPct int `json:"repairs_pct"`
	TakenBack  int `json:"taken_back"`
}

// PaceWeekOut is what happened in seven days.
type PaceWeekOut struct {
	Done int `json:"done"`
	// Enough: enough tasks were done to judge the share of repairs.
	Enough  bool `json:"enough"`
	NotLive int  `json:"not_live"`
	// MedianHours from the start of a task to production, of the Timed tasks where both are known.
	MedianHours *float64 `json:"median_hours,omitempty"`
	Timed       int      `json:"timed"`
	EnoughTimed bool     `json:"enough_timed"`
	Repairs     int      `json:"repairs"`
	// RepairsPct is rounded up to a tenth, as on the page: over a limit it never reads as the limit.
	RepairsPct float64 `json:"repairs_pct"`
	// RepairsOver is never true without Enough.
	RepairsOver   bool `json:"repairs_over"`
	TakenBack     int  `json:"taken_back"`
	Rollbacks     int  `json:"rollbacks"`
	Reopened      int  `json:"reopened"`
	TakenBackOver bool `json:"taken_back_over"`
}

// WithPaces lets get_project report the project's pace.
func (s *Server) WithPaces(p Paces) *Server {
	s.paces = p
	return s
}

// projectPace reads the stored count for get_project. It never counts: that is done in
// the background. A missing or unread count is said, because no block would read as fine.
func (s *Server) projectPace(ctx context.Context, p *projectmodel.Project) *ProjectPaceOut {
	if s.paces == nil {
		return nil
	}
	row, err := s.paces.Newest(ctx, p.ID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("project pace not read", zap.String("project", p.Key), zap.Error(err))
		return &ProjectPaceOut{Problem: "the pace could not be read now: ask again, do not take it for fine"}
	}
	if row == nil {
		return &ProjectPaceOut{Problem: "not counted yet"}
	}
	repairs, back := p.Settings.PaceLimits()
	limits := &PaceLimitsOut{RepairsPct: repairs, TakenBack: back}
	return &ProjectPaceOut{
		CountedAt: row.CountedAt.UTC().Format(time.RFC3339), Stale: pacemodel.Stale(row.CountedAt, utc.Now()), Limits: limits,
		ThisWeek: paceWeek(&row.This, limits), WeekBefore: paceWeek(&row.Before, limits),
	}
}

func paceWeek(w *pacemodel.Week, limits *PaceLimitsOut) *PaceWeekOut {
	return &PaceWeekOut{
		Done: w.Done, Enough: w.Enough, NotLive: w.NotLive,
		MedianHours: w.MedianHours, Timed: w.Timed, EnoughTimed: w.EnoughTimed(),
		Repairs: w.Repairs, RepairsPct: float64(w.RepairsTenths()) / 10, RepairsOver: w.RepairsOver(limits.RepairsPct),
		TakenBack: w.TakenBack(), Rollbacks: w.Rollbacks, Reopened: w.Reopened, TakenBackOver: w.TakenBackOver(limits.TakenBack),
	}
}
