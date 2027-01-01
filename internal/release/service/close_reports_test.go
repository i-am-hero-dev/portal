package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	servicemocks "iamhero.dev/internal/release/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestNotClosable_AReportOKOfAnEarlierReport(t *testing.T) {
	task := bson.NewObjectID()
	at := utc.Now()
	report := func(after time.Duration) *taskmodel.Comment {
		return &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: at.Add(after), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}}
	}
	old, newer := report(0), report(time.Minute)
	verdicts := servicemocks.NewVerdicts(t)
	verdicts.EXPECT().HandedOver(mock.Anything, []bson.ObjectID{task}).Return([]*taskmodel.Comment{old, newer}, nil).Once()
	s := &Service{cfg: Config{Verdicts: verdicts}}
	f := &release.CloseFacts{Verdicts: []release.Verdict{{OK: true, Report: old.ID}, {OK: true, Report: newer.ID}, {OK: true, SHA: "aaaaaaa"}}}

	require.NoError(t, s.dropStaleReports(t.Context(), task, f))
	assert.Equal(t, []release.Verdict{{OK: true, Report: newer.ID}, {OK: true, SHA: "aaaaaaa"}}, f.Verdicts)

	plain := &release.CloseFacts{Verdicts: []release.Verdict{{OK: true, SHA: "aaaaaaa"}}}
	require.NoError(t, s.dropStaleReports(t.Context(), task, plain)) // nothing is read for it
}
