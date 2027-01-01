// report_opinion.go: the reviewer of a report is of another model than its work. A commit
// is judged by the merge gate; a report passes no gate, so it is checked here.
package mcpserver

import (
	"context"
	"fmt"
	"time"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ReportOpinion says why a session is no second opinion on the report of t, "" when it is.
type ReportOpinion interface {
	OfReport(ctx context.Context, t *taskmodel.Task, actorID, session string, at time.Time) (string, error)
}

// WithReportOpinion lets sessions review reports. Without it no session is let to.
func (s *Server) WithReportOpinion(o ReportOpinion) { s.reportOpinion = o }

var errNoOpinion = errx.Conflict("this server cannot tell which models did the work, so no open session reviews a report: start a hosted review")

// independentOnReport refuses a session that may be of the model that did the work.
// session "" is the caller itself.
func (s *Server) independentOnReport(ctx context.Context, t *taskmodel.Task, session string) error {
	if s.reportOpinion == nil {
		return errNoOpinion
	}
	why, err := s.reportOpinion.OfReport(ctx, t, actor.FromContext(ctx, tenant.Get(ctx)).ID, session, utc.Now())
	if err != nil {
		return fmt.Errorf("check the model of the reviewer: %w", err)
	}
	if why != "" {
		return errx.Conflict(why + ". Nothing was stored")
	}
	return nil
}
