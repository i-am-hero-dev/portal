package rulescheck_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/rulescheck/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

var head, base = strings.Repeat("a1", 20), strings.Repeat("b2", 20)

func TestService_Queue(t *testing.T) {
	good := rulescheck.Job{OwnerID: "alice", Repo: "Acme/Shop", Number: 3, Head: head, Base: base}
	jobs := mocks.NewQueue(t)
	jobs.EXPECT().Add(mock.Anything, mock.MatchedBy(func(j *rulescheck.Job) bool {
		return j.TenantID == "acme" && j.Repo == "acme/shop" && !j.CreatedAt.IsZero()
	})).Return(&good, nil).Once()
	s := &rulescheck.Service{Jobs: jobs}
	ctx := tenant.Set(t.Context(), "acme")
	_, err := s.Queue(ctx, &good)
	require.NoError(t, err)

	for name, spoil := range map[string]func(*rulescheck.Job){
		"short head": func(j *rulescheck.Job) { j.Head = head[:12] },
		"a branch":   func(j *rulescheck.Job) { j.Base = "main" },
		"no repo":    func(j *rulescheck.Job) { j.Repo = "shop" },
		"no number":  func(j *rulescheck.Job) { j.Number = 0 },
		"no owner":   func(j *rulescheck.Job) { j.OwnerID = "" },
	} {
		bad := good
		spoil(&bad)
		_, err = s.Queue(ctx, &bad)
		assert.Equal(t, "VALIDATION_ERROR", errx.ErrorCode(err), name)
	}
}

func TestService_Lease_WhoAsksTheStore(t *testing.T) {
	holding := []model.Checkout{{Repo: "Acme/Shop", Folder: "/a"}, {Repo: "acme/shop", Folder: "/b"}}
	jobs := mocks.NewQueue(t)
	jobs.EXPECT().Take(mock.Anything, mock.Anything, []string{"acme/shop"}, mock.Anything).Return(&rulescheck.Job{Repo: "acme/shop"}, nil).Once()
	s := &rulescheck.Service{Jobs: jobs, Every: time.Millisecond}
	for name, st := range map[string]model.Status{
		"test jobs off": {Checkouts: holding},
		"no checkout":   {TestJobs: true},
	} {
		_, err := s.Lease(t.Context(), &model.Runner{Status: st}, time.Millisecond, nil)
		assert.ErrorIs(t, err, rulescheck.ErrNoJob, name)
	}
	_, err := s.Lease(t.Context(), &model.Runner{Status: model.Status{TestJobs: true, Checkouts: holding}}, time.Millisecond,
		func(context.Context) (*model.Runner, error) {
			return &model.Runner{Status: model.Status{TestJobs: true, Checkouts: holding}}, nil
		})
	require.NoError(t, err)
}

func TestService_Report_BoundsTheOutcome(t *testing.T) {
	id := bson.NewObjectID().Hex()
	jobs := mocks.NewQueue(t)
	var stored []proto.RulesReport
	jobs.EXPECT().Report(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, _ *model.Runner, _ bson.ObjectID, r *proto.RulesReport, _ time.Time) {
			stored = append(stored, *r)
		}).Return(nil)
	s := &rulescheck.Service{Jobs: jobs}
	send := func(r proto.RulesReport) error { return s.Report(t.Context(), &model.Runner{}, id, &r) }

	for name, r := range map[string]proto.RulesReport{
		"clean":           {State: proto.RulesClean},
		"skipped":         {State: proto.RulesSkipped},
		"20 lines":        {State: proto.RulesFindings, Findings: strings.Repeat("rule: x\n", 20)},
		"4000 characters": {State: proto.RulesFindings, Findings: strings.Repeat("ї", 4000)},
		"a long reason":   {State: proto.RulesError, Reason: strings.Repeat("ї", 400)},
	} {
		assert.NoError(t, send(r), name)
	}
	require.Len(t, stored, 5)
	for _, r := range stored {
		assert.LessOrEqual(t, len([]rune(r.Reason)), 300)
	}
	for name, r := range map[string]proto.RulesReport{
		"21 lines":             {State: proto.RulesFindings, Findings: strings.Repeat("rule: x\n", 21)},
		"4001 characters":      {State: proto.RulesFindings, Findings: strings.Repeat("ї", 4001)},
		"findings without any": {State: proto.RulesFindings, Findings: " \n"},
		"clean with findings":  {State: proto.RulesClean, Findings: "rule: x"},
		"error with findings":  {State: proto.RulesError, Reason: "x", Findings: "rule: x"},
		"error without reason": {State: proto.RulesError},
		"a state of the hub":   {State: proto.RulesLeased},
	} {
		assert.Equal(t, "VALIDATION_ERROR", errx.ErrorCode(send(r)), name)
	}
	assert.Equal(t, "VALIDATION_ERROR", errx.ErrorCode(s.Report(t.Context(), &model.Runner{}, "x", &proto.RulesReport{State: proto.RulesClean})))
}
