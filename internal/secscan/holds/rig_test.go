package holds_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/secscan/holds"
	"iamhero.dev/internal/secscan/holds/mocks"
	scanmocks "iamhero.dev/internal/secscan/mocks"
	"iamhero.dev/internal/secscan/model"
)

var (
	now  = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	prod = strings.Repeat("a", 40)
	sha  = strings.Repeat("b", 40)
)

type rig struct {
	*holds.Sweeper
	store   *mocks.Store
	lines   *mocks.Lines
	release *mocks.Release
	github  *scanmocks.GitHub
	repo    *scanmocks.Repo
	logs    *observer.ObservedLogs
}

func newRig(t *testing.T) *rig {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	r := &rig{store: mocks.NewStore(t), lines: mocks.NewLines(t), release: mocks.NewRelease(t),
		github: scanmocks.NewGitHub(t), repo: scanmocks.NewRepo(t), logs: logs}
	r.Sweeper = &holds.Sweeper{Store: r.store, Lines: r.lines, GitHub: r.github, Release: r.release,
		Now: func() time.Time { return now }, Log: zap.New(core)}
	return r
}

// finding is a pending secret with its task, found an hour ago.
func finding() model.Finding {
	return model.Finding{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), Repo: "acme/shop", SHA: sha,
		Rule: "secret", Path: "app/config.go", Line: 7, FoundAt: now.Add(-time.Hour), TaskKey: "DEMO-7", Hold: model.HoldPending}
}

// line has production and the commits after it, read for that production.
func line(commits ...string) *releasemodel.Line {
	l := &releasemodel.Line{Repo: "acme/shop", Production: prod, Base: prod}
	for _, c := range commits {
		l.Commits = append(l.Commits, releasemodel.Commit{SHA: c})
	}
	return l
}

// queued puts the findings in the two queues.
func (r *rig) queued(holding, pending []model.Finding) {
	r.store.EXPECT().HoldQueue(mock.Anything, model.HoldHolding, holds.Batch).Return(holding, nil).Once()
	r.store.EXPECT().HoldQueue(mock.Anything, model.HoldPending, holds.Batch).Return(pending, nil).Once()
}

// decides expects the one write that moves the finding out of the state.
func (r *rig) decides(f model.Finding, from, to string, won bool) {
	r.store.EXPECT().DecideHold(mock.Anything, f.ID, from, to, mock.Anything).Return(won, nil).Once()
}

// looked expects a look that leaves the finding where it is.
func (r *rig) looked(f model.Finding, state string) {
	r.store.EXPECT().LookedAtHold(mock.Anything, f.ID, state, now).Return(nil).Once()
}

// holdsOnce expects the hold of the finding and returns the request.
func (r *rig) holdsOnce(f model.Finding, err error) *release.SystemHold {
	got := &release.SystemHold{}
	r.release.EXPECT().HoldOnce(mock.Anything, f.ProjectID, mock.Anything).
		RunAndReturn(func(_ context.Context, _ bson.ObjectID, in *release.SystemHold) (*releasemodel.Mark, error) {
			*got = *in
			return &releasemodel.Mark{ID: bson.NewObjectID()}, err
		}).Once()
	return got
}

// between is what GitHub says that the commit has and production has not.
func (r *rig) between(f model.Finding, total int, known bool, err error) {
	r.github.EXPECT().OpenScan(mock.Anything, "alice", f.ProjectID, "acme/shop").Return(r.repo, nil).Once()
	r.repo.EXPECT().Between(mock.Anything, prod, f.SHA, 1).Return(nil, total, known, err).Once()
}
