package mcpserver

import (
	"context"
	"math"
	"time"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// StandingView is how far a task in review or on hold has got. It has facts
// only: what counts as stuck is for the reader to say.
type StandingView struct {
	Verdict   string `json:"verdict"` // the last one that counts: ok, back, or none
	VerdictAt string `json:"verdict_at,omitempty"`
	// Unreviewed: the work was handed over again after that verdict, which is not
	// about what there is now.
	Unreviewed bool   `json:"unreviewed,omitempty"`
	SHA        string `json:"sha,omitempty"` // the reviewed commit
	// Deployed says whether that commit is on production; left out when iamhero
	// has no delivery record of it.
	Deployed      *bool `json:"deployed,omitempty"`
	OpenQuestions int   `json:"open_questions"` // that wait for the owner
	// Unanswered are the @manual and @prod scenarios without a result.
	Unanswered       []string `json:"unanswered_scenarios"`
	HoursSinceChange float64  `json:"hours_since_change"`
}

// addWaits adds what the tasks wait for and, in a list of review or hold, how far
// they have got.
func (s *Server) addWaits(ctx context.Context, status string, tasks []*model.Task, views []TaskView) (err error) {
	together(
		func() { s.addHolds(ctx, tasks, views) },
		func() {
			if status == model.StatusReview || status == model.StatusHold {
				err = s.addStandings(ctx, tasks, views)
			}
		},
	)
	return err
}

// addStandings sets Standing of views, which show tasks in the same order. A
// failure fails the call: the reader must not take "not read" for "nothing there".
func (s *Server) addStandings(ctx context.Context, tasks []*model.Task, views []TaskView) error {
	reader, ok := s.cfg.Holds.(task.Standings)
	if !ok {
		return nil
	}
	all, err := reader.Standings(ctx, tasks)
	if err != nil {
		return err
	}
	now := utc.Now()
	for i, t := range tasks {
		if st := all[t.ID]; st != nil {
			views[i].Standing = standingView(st, now)
		}
	}
	return nil
}

func standingView(st *task.Standing, now time.Time) *StandingView {
	v := &StandingView{
		Verdict: st.Verdict, Unreviewed: st.Unreviewed, SHA: st.SHA, Deployed: st.Live, OpenQuestions: st.OpenQuestions, Unanswered: st.Unanswered,
		HoursSinceChange: math.Round(max(0, now.Sub(st.ChangedAt).Hours())*10) / 10,
	}
	if v.Unanswered == nil {
		v.Unanswered = []string{}
	}
	if v.Verdict == "" {
		v.Verdict = "none"
	} else {
		v.VerdictAt = st.VerdictAt.UTC().Format(time.RFC3339)
	}
	return v
}
