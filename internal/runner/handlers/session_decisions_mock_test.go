package handlers_test

import (
	"context"
	"slices"
	"strings"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// keepsDecisions records every decision that the service asks the store to
// write. The first one of a request is taken and put on the run for the page.
func (a *approvalEnv) keepsDecisions() *[]model.ApprovalRecord {
	asked := &[]model.ApprovalRecord{}
	write := func(open bool) func(context.Context, *model.Run, *model.ApprovalRecord) (bool, error) {
		return func(ctx context.Context, r *model.Run, rec *model.ApprovalRecord) (bool, error) {
			kept := *rec // Fiber reuses the memory of a form value after the request
			kept.Handle, kept.Decision = strings.Clone(rec.Handle), strings.Clone(rec.Decision)
			kept.IP, kept.Device = strings.Clone(rec.IP), strings.Clone(rec.Device)
			*asked = append(*asked, kept)
			fresh, err := lastRuns.Get(ctx, r.TenantID, r.ID)
			if err != nil {
				return false, err
			}
			pending := fresh.PendingApprovals()
			i := slices.IndexFunc(pending, func(p model.SessionApproval) bool { return p.Handle == kept.Handle })
			if fresh.SettledApproval(kept.Handle) != nil || open != (i >= 0) {
				return false, nil
			}
			set := bson.D{{Key: "approvalLog", Value: append(fresh.ApprovalLog, kept)}}
			if open {
				pending[i].Decision, pending[i].Via = kept.Decision, kept.Via
				set = append(set, bson.E{Key: "sessionApprovals.pending", Value: pending})
			}
			return true, lastRuns.Set(ctx, r.TenantID, r.ID, set)
		}
	}
	a.approvals.EXPECT().Answer(a.underLease(), a.theRun(), mock.Anything).RunAndReturn(write(true)).Maybe()
	a.approvals.EXPECT().Settle(a.underLease(), a.theRun(), mock.Anything).RunAndReturn(write(false)).Maybe()
	a.approvals.EXPECT().Judged(a.underLease(), a.theRun(), mock.Anything).RunAndReturn(write(false)).Maybe()
	return asked
}

// takesNoAnswer is the store that does not write the next answer.
func (a *approvalEnv) takesNoAnswer(handle string) {
	a.approvals.EXPECT().Answer(a.underLease(), a.theRun(), mock.MatchedBy(func(rec *model.ApprovalRecord) bool {
		return rec.Handle == handle
	})).Return(false, nil).Once()
}
