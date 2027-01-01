package temporal

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/wal"
	walmocks "iamhero.dev/internal/wal/mocks"
	walmodel "iamhero.dev/internal/wal/model"
	walsvc "iamhero.dev/internal/wal/service"
	"iamhero.dev/pkg/errx"
)

// logbook is the real WAL on a mock of its storage.
type logbook struct {
	storage *walmocks.Storage
	svc     *walsvc.Service
	zap     *zap.Logger
	gone    bool // the project was deleted
	calls   int
	told    int // announcements
}

func (l *logbook) add(ctx context.Context, _ bson.ObjectID, r *secscan.Report) error {
	l.calls++
	if l.gone {
		return errx.NotFound("the project was deleted")
	}
	_, err := l.svc.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: r.Title, Body: r.Body, Author: "Security scan", Key: r.Key})
	return err
}

// logs has the reports of this step go to a WAL, which is asked to add this many.
func (r *rig) logs(times int) {
	r.t.Helper()
	if r.log.zap == nil {
		r.log.zap = zap.NewNop()
	}
	r.reports.EXPECT().Add(alice, r.id, mock.Anything).RunAndReturn(r.log.add).Times(times)
	r.log.storage = walmocks.NewStorage(r.t)
	projects, publisher := walmocks.NewProjectChecker(r.t), eventmocks.NewPublisher(r.t)
	projects.EXPECT().Check(mock.Anything, "DEMO").Return(nil).Maybe()
	publisher.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *eventmodel.Event) error { r.log.told++; return nil }).Maybe()
	var err error
	r.log.svc, err = walsvc.New(walsvc.Config{Storage: r.log.storage, Projects: projects, Publisher: publisher, Logger: r.log.zap})
	require.NoError(r.t, err)
}

// inserts expects entries to be added to the WAL.
func (r *rig) inserts(times int) {
	r.log.storage.EXPECT().Insert(alice, mock.Anything).Return(true, nil).Times(times)
}

// reported expects the result to be stored and one entry to be added.
func (r *rig) reported() {
	r.store.EXPECT().Finish(alice, r.id, mock.Anything).RunAndReturn(accept).Once()
	r.logs(1)
	r.inserts(1)
}

// entries are those that were offered to the WAL in this step.
func (r *rig) entries() []walmodel.Entry {
	r.t.Helper()
	var out []walmodel.Entry
	for _, args := range calls(r.log.storage.Calls, "Insert") {
		e, ok := args.Get(1).(*walmodel.Entry)
		require.True(r.t, ok)
		out = append(out, *e)
	}
	return out
}
