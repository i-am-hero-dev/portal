package mergeclose_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/mergeclose/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/wal"
	walmodel "iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// many is what the stores hold. The mocks of sweep read and change it.
type many struct {
	t      *testing.T
	tasks  []*taskmodel.Task
	recs   map[string][]model.Delivery // by tenant
	kept   map[string]mergeclose.Noted // by task
	notes  map[string]*wal.AppendInput // by tenant and Key
	failOn string                      // the task whose entry is not stored
	lose   string                      // the task whose entry is stored and its answer lost
	unread bson.ObjectID               // the task whose merges cannot be read
}

func newMany(t *testing.T) *many {
	t.Helper()
	return &many{t: t, recs: map[string][]model.Delivery{}, kept: map[string]mergeclose.Noted{}, notes: map[string]*wal.AppendInput{}}
}

func (m *many) append(ctx context.Context, in *wal.AppendInput) (*walmodel.Entry, error) {
	if in.TaskKeys[0] == m.failOn {
		return nil, errors.New("db down")
	}
	if at := tenant.MustGet(ctx) + "/" + in.Key; m.notes[at] == nil {
		m.notes[at] = in
	}
	if in.TaskKeys[0] == m.lose {
		return nil, errors.New("connection lost")
	}
	return &walmodel.Entry{}, nil
}

func (m *many) keepAll(_ context.Context, found []mergeclose.Found, since time.Time) error {
	for _, f := range found {
		if _, there := m.kept[f.TaskID]; !there {
			m.kept[f.TaskID] = mergeclose.Noted{Found: f, Since: since}
		}
	}
	return nil
}

func (m *many) sweep() *mergeclose.Sweep {
	tasks, records, kept, notes := mocks.NewMayClose(m.t), mocks.NewSweepRecords(m.t), mocks.NewKept(m.t), mocks.NewNotes(m.t)
	tasks.EXPECT().FindMayCloseAnywhere(mock.Anything).Return(m.tasks, nil).Maybe()
	tasks.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
		for _, t := range m.tasks {
			if t.ID == id && t.TenantID == tenant.MustGet(ctx) {
				return t, nil
			}
		}
		return nil, errx.NotFound("no such task")
	}).Maybe()
	records.EXPECT().ByTasks(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, ids []bson.ObjectID) ([]model.Delivery, error) {
		if !m.unread.IsZero() && slices.Contains(ids, m.unread) {
			return nil, errors.New("db down")
		}
		return slices.DeleteFunc(slices.Clone(m.recs[tenant.MustGet(ctx)]), func(d model.Delivery) bool { return !slices.Contains(ids, d.TaskID) }), nil
	}).Maybe()
	records.EXPECT().DeployedRepos(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, repos []string) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(repos), func(r string) bool { return r == "acme/lib" }), nil
	}).Maybe()
	kept.EXPECT().Keep(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(m.keepAll).Maybe()
	kept.EXPECT().All(mock.Anything).RunAndReturn(func(context.Context) ([]mergeclose.Noted, error) { return slices.Collect(maps.Values(m.kept)), nil }).Maybe()
	kept.EXPECT().Drop(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) error { delete(m.kept, id); return nil }).Maybe()
	notes.EXPECT().Append(mock.Anything, mock.Anything).RunAndReturn(m.append).Maybe()
	return &mergeclose.Sweep{Tasks: tasks, Records: records, Kept: kept, Notes: notes}
}

func (m *many) keep(t *taskmodel.Task) {
	m.kept[t.ID.Hex()] = mergeclose.Noted{Found: mergeclose.Found{TenantID: t.TenantID, TaskID: t.ID.Hex(), Key: t.Key, Pulls: "#1 of acme/app"}, Since: released}
}

func (m *many) named() (keys []string) {
	for _, n := range m.notes {
		keys = append(keys, n.TaskKeys...)
	}
	slices.Sort(keys)
	return keys
}

func closes(t *taskmodel.Task, by string, at time.Time) {
	t.Status, t.StatusHistory = taskmodel.StatusDone, append(t.StatusHistory, taskmodel.StatusChange{To: taskmodel.StatusDone, ChangedBy: by, ChangedAt: at})
}

var released = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func (m *many) add(tenantID, key string, live bool, prs ...model.PR) *taskmodel.Task {
	t := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: tenantID, Key: key, Status: taskmodel.StatusReview}
	rec := model.Delivery{TenantID: tenantID, TaskID: t.ID, TaskKey: key, PRs: prs}
	for i := range prs {
		c := model.Commit{Repo: prs[i].Repo, SHA: prs[i].MergeSHA, OnDefault: true}
		if live {
			c.ReleasedAt = released
		}
		rec.Commits = append(rec.Commits, c)
	}
	m.tasks, m.recs[tenantID] = append(m.tasks, t), append(m.recs[tenantID], rec)
	return t
}

func mergedPR(number int) model.PR {
	return model.PR{Repo: "acme/app", Number: number, State: model.PRMerged, Base: "main", MergeSHA: "9999999999999999999999999999999999999999"}
}
