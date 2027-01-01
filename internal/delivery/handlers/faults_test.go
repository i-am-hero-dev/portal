package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/service"
	servicemocks "iamhero.dev/internal/delivery/service/mocks"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/tenant"
)

const live = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

var ofAlice = mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })

// marked are the stored records of two tasks whose commit is in the release.
type marked struct {
	t     *testing.T
	store *mocks.Storage
	recs  []*model.Delivery
	saves []*mock.Call // in the order they have to come
}

func newMarked(t *testing.T) *marked {
	t.Helper()
	m := &marked{t: t, store: mocks.NewStorage(t)}
	for _, key := range []string{"DEMO-1", "DEMO-2"} {
		rec := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, Version: 1, Commits: []model.Commit{{Repo: "acme/app", SHA: live, OnDefault: true}}}
		at := len(m.recs)
		m.recs = append(m.recs, rec)
		m.store.EXPECT().Find(ofAlice, rec.TaskID).RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*model.Delivery, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return copyOf(t, m.recs[at]), nil
		}).Maybe()
	}
	m.store.EXPECT().WithCommits(ofAlice, []string{live}).RunAndReturn(func(ctx context.Context, _ []string) ([]model.Delivery, error) {
		return []model.Delivery{*copyOf(t, m.recs[0]), *copyOf(t, m.recs[1])}, ctx.Err()
	}).Maybe()
	return m
}

// save expects the next write to be of the record i. then says whether it is stored, and
// what the service is told.
func (m *marked) save(i int, then func() (stored bool, err error)) {
	m.t.Helper()
	ofTask := mock.MatchedBy(func(d *model.Delivery) bool { return d.TaskID == m.recs[i].TaskID })
	call := m.store.EXPECT().Save(ofAlice, ofTask).RunAndReturn(func(_ context.Context, d *model.Delivery) error {
		assert.Equal(m.t, m.recs[i].Version, d.Version, "changed from what was read last")
		stored, err := then()
		if stored {
			m.recs[i] = copyOf(m.t, d)
			m.recs[i].Version++
		}
		if err == nil {
			d.Version++
		}
		return err
	}).Once()
	m.saves = append(m.saves, call)
}

// copyOf is the record as the database gives it back: it shares nothing with d.
func copyOf(t *testing.T, d *model.Delivery) *model.Delivery {
	t.Helper()
	raw, err := bson.Marshal(d)
	require.NoError(t, err)
	var out model.Delivery
	require.NoError(t, bson.Unmarshal(raw, &out))
	return &out
}

func stored() (bool, error)     { return true, nil }
func refused() (bool, error)    { return false, faults.ErrInjected }
func lostAnswer() (bool, error) { return true, faults.ErrInjected }

// A release has the commits of two tasks, and something fails while its marker is
// handled. The deploy script sends the marker again: both tasks are deployed, and a task
// that was marked the first time only keeps when it was marked last. Its time stays.
func TestDeploy_TheMarkerIsSentAgainAfterAFault(t *testing.T) {
	marker := faults.Call(http.MethodPost, "/api/v1/deploys")
	for name, c := range map[string]struct {
		first  func(m *marked, api *faults.Transport, stop func())
		marked int // tasks that the first try marks
	}{
		"the answer to the script is lost": {func(m *marked, api *faults.Transport, _ func()) {
			m.save(0, stored)
			m.save(1, stored)
			api.LoseAnswer(1, marker)
		}, 2},
		"the second task is not stored": {func(m *marked, _ *faults.Transport, _ func()) {
			m.save(0, stored)
			m.save(1, refused)
		}, 1},
		"the answer of MongoDB is lost": {func(m *marked, _ *faults.Transport, _ func()) { m.save(0, lostAnswer) }, 1},
		"stopped after the first task": {func(m *marked, _ *faults.Transport, stop func()) {
			m.save(0, func() (bool, error) { stop(); return true, nil })
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			m, now := newMarked(t), time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			ctx, first := tenant.Set(context.Background(), "alice"), now
			svc, err := service.New(service.Config{
				Storage: m.store, Routes: servicemocks.NewRepoRoutes(t), Tasks: servicemocks.NewTasks(t), Installs: servicemocks.NewInstallations(t),
				Logger: zap.NewNop(), Clock: func() time.Time { return now },
			})
			require.NoError(t, err)

			try, stop := faults.CancelAfter(t, ctx, 1)
			app := fiber.New()
			app.Use(func(c fiber.Ctx) error { c.SetContext(try); return c.Next() })
			New(svc).RegisterRoutes(app)
			api := faults.NewTransport(t, faults.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
				return app.Test(r, dockertool.RequestLimit)
			}))
			c.first(m, api, stop)
			m.save(0, stored) // the second marker writes both
			m.save(1, stored)
			mock.InOrder(m.saves...)

			_, ok := sendMarker(t, api)
			require.False(t, ok)
			require.Equal(t, c.marked, m.deployed(first, first, 2))

			now, try = now.Add(time.Minute), ctx
			answer, ok := sendMarker(t, api)
			require.True(t, ok, answer)
			assert.Contains(t, answer, "DEMO-1")
			assert.Contains(t, answer, "DEMO-2")
			assert.Equal(t, c.marked, m.deployed(first, now, 3), "their time stays")
			assert.Equal(t, 2-c.marked, m.deployed(now, now, 2))
		})
	}
}

// sendMarker is the deploy script; ok is false when it has to send the marker again.
func sendMarker(t *testing.T, api *faults.Transport) (answer string, ok bool) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/deploys", strings.NewReader(`{"env":"production","sha":"`+live+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := api.RoundTrip(req)
	if err != nil {
		require.ErrorIs(t, err, faults.ErrInjected)
		return "", false
	}
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return string(body), resp.StatusCode == http.StatusOK
}

// deployed counts the stored tasks that are live since at.
func (m *marked) deployed(at, marked time.Time, version int) (n int) {
	m.t.Helper()
	for _, d := range m.recs {
		if len(d.Deploys) == 1 && d.Deploys[0].At.Equal(at) {
			n++
			assert.EqualValues(m.t, version, d.Version, "written once by each marker")
			assert.True(m.t, d.UpdatedAt.Equal(at), "nothing else changed since")
			assert.True(m.t, d.Deploys[0].MarkedAt.Equal(marked) && d.Commits[0].MarkedAt.Equal(marked))
			assert.True(m.t, d.Commits[0].ReleasedAt.Equal(at))
		}
	}
	return n
}
