//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	"iamhero.dev/internal/event"
	pm "iamhero.dev/internal/project/model"
	ps "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task/followup"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type findingRig struct {
	ctx   context.Context
	store *storage.MongoStorage
	file  *followup.Service
	src   *model.Task
	fault *faults.Mongo
}

func findingsFor(t *testing.T, lose bool) findingRig {
	ses, store := packageTasks(t)
	var fault *faults.Mongo
	log := zap.NewNop()
	if lose {
		fault = faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection("tasks").Database().Name())
		store = storage.NewMongoStorage(fault.Session(), log)
	}
	ctx := tenant.Set(t.Context(), runTenant("findings"))
	projects := ps.NewMongoStorage(ses, log)
	p := &pm.Project{ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), Name: "Demo", Key: "DEMO"}
	require.NoError(t, projects.Create(ctx, p))
	tasks, err := service.New(service.Config{Storage: store, ProjectStorage: projects, Publisher: event.NewNoopPublisher(log), AuditService: auditmocks.NewService(t), Logger: log})
	require.NoError(t, err)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	f := followup.New(tasks, service.NewLinkQueryService(store), followup.NewRedisLock(rdb, log), "https://hub.test").WithRecords(store)
	src := &model.Task{TenantID: p.TenantID, ProjectID: p.ID, ID: bson.NewObjectID(), Key: "DEMO-900", Title: "Example"}
	return findingRig{ctx, store, f, src, fault}
}
func report() []model.ReviewPoint {
	return []model.ReviewPoint{{Where: "pkg/test.go:12", What: "Missing check", Fix: "Check it"}}
}

func TestFindingRace(t *testing.T) {
	r := findingsFor(t, false)
	other := *r.src
	other.ID, other.Key = bson.NewObjectID(), "DEMO-901"
	var wg sync.WaitGroup
	var keys [2]string
	var errs [2]error
	for i, src := range []*model.Task{r.src, &other} {
		wg.Go(func() { keys[i], errs[i] = r.file.FileVerdict(r.ctx, src, "v", "", report()) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.NotEmpty(t, keys[0])
	require.Equal(t, keys[0], keys[1])
	k := report()[0].FindingKey()
	rows, err := r.store.Findings(r.ctx, r.src.ProjectID, []string{k}, model.FindingReview{})
	require.NoError(t, err)
	require.Len(t, rows[k].Reviews, 2)
	require.Equal(t, keys[0], rows[k].Destination)
}
func TestFindingRecovery(t *testing.T) {
	for _, coll := range []string{"review_findings", "tasks"} {
		t.Run(coll, func(t *testing.T) {
			r := findingsFor(t, true)
			if coll == "tasks" {
				r.fault.After("tasks", 1, func() { r.fault.Fail("review_findings", 1) })
			} else {
				r.fault.LoseAnswer(coll, 1)
			}
			_, err := r.file.FileVerdict(r.ctx, r.src, "v", "", report())
			require.Error(t, err)
			if coll == "tasks" {
				tk, e := r.store.FindByKey(r.ctx, "DEMO-1")
				require.NoError(t, e)
				tk.Claim = &model.Claim{ActorID: "owner", ExpiresAt: utc.Now().Add(time.Hour)}
				won, claimErr := r.store.SetClaim(r.ctx, tk.ID, tk.Claim, utc.Now())
				require.NoError(t, claimErr)
				require.True(t, won)
			}
			key, err := r.file.FileVerdict(r.ctx, r.src, "v", "", report())
			require.NoError(t, err)
			require.Equal(t, "DEMO-1", key)
		})
	}
}
func TestFindingBatch(t *testing.T) {
	r := findingsFor(t, false)
	pts := make([]model.ReviewPoint, 20)
	for i := range pts {
		pts[i] = model.ReviewPoint{What: fmt.Sprintf("Problem %d", i)}
	}
	for _, v := range []string{"first", "second"} {
		ctx, stats := mg.WithOpStats(r.ctx)
		start := time.Now()
		key, err := r.file.FileVerdict(ctx, r.src, v, "", pts)
		t.Logf("%s elapsed=%s mongo_ops=%d mongo_time=%s", v, time.Since(start), stats.Ops(), stats.Time())
		require.NoError(t, err)
		require.NotEmpty(t, key)
		for _, p := range pts {
			require.Equal(t, key, p.Destination)
		}
	}
}
func TestFindingRecurrence(t *testing.T) {
	r := findingsFor(t, false)
	file := func(v string, start time.Time) string {
		ctx := followup.Protect(r.ctx, &model.Review{StartedAt: start})
		key, err := r.file.FileVerdict(ctx, r.src, v, "", report())
		require.NoError(t, err)
		return key
	}
	now := utc.Now().Truncate(time.Millisecond)
	old := file("a", now)
	tk, err := r.store.FindByKey(r.ctx, old)
	require.NoError(t, err)
	tk.Status = model.StatusDone
	tk.StatusHistory = []model.StatusChange{{To: model.StatusDone, ChangedAt: now}}
	require.NoError(t, r.store.Update(r.ctx, tk))
	require.Equal(t, old, file("b", now.Add(-time.Minute)))
	next := file("c", now)
	require.NotEqual(t, old, next)
	require.Equal(t, old, file("a", now))
	tk, err = r.store.FindByKey(r.ctx, next)
	require.NoError(t, err)
	tk.Status = model.StatusCancelled
	require.NoError(t, r.store.Update(r.ctx, tk))
	require.NotEqual(t, next, file("d", now))
}

func TestFindingClaim(t *testing.T) {
	r := findingsFor(t, false)
	key, err := r.file.FileVerdict(r.ctx, r.src, "a", "", report())
	require.NoError(t, err)
	tk, err := r.store.FindByKey(r.ctx, key)
	require.NoError(t, err)
	tk.Claim = &model.Claim{ActorID: "agent", ExpiresAt: utc.Now().Add(time.Hour)}
	won, claimErr := r.store.SetClaim(r.ctx, tk.ID, tk.Claim, utc.Now())
	require.NoError(t, claimErr)
	require.True(t, won)
	before, err := r.store.FindByKey(r.ctx, key)
	require.NoError(t, err)
	require.True(t, before.Claim.ActiveAt(utc.Now()))
	pts := append(report(), model.ReviewPoint{What: "Another issue"})
	next, err := r.file.FileVerdict(r.ctx, r.src, "b", "", pts)
	require.NoError(t, err)
	require.Equal(t, key, next)
	require.Equal(t, key, pts[0].Destination)
	require.True(t, pts[0].Reused)
	require.Equal(t, key, pts[1].Destination)
	after, err := r.store.FindByKey(r.ctx, key)
	require.NoError(t, err)
	require.Equal(t, before.Claim, after.Claim, "the holder keeps it")
	require.Equal(t, 1, strings.Count(after.Description, pts[0].What))
	require.Equal(t, 1, strings.Count(after.Description, pts[1].What))
}
func TestFindingScope(t *testing.T) {
	r := findingsFor(t, false)
	k := report()[0].FindingKey()
	for _, other := range []bool{true, false} {
		ctx, project := r.ctx, r.src.ProjectID
		if other {
			ctx = tenant.Set(ctx, runTenant("foreign"))
		} else {
			project = bson.NewObjectID()
		}
		ok, err := r.store.WriteFindings(ctx, project, []model.FindingWrite{{Key: k, Destination: "OTHER-9", Review: model.FindingReview{Marker: "other"}}})
		require.NoError(t, err)
		require.True(t, ok)
	}
	key, err := r.file.FileVerdict(r.ctx, r.src, "v", "", report())
	require.NoError(t, err)
	require.Equal(t, "DEMO-1", key)
}

func TestFindingLegacy(t *testing.T) {
	r := findingsFor(t, false)
	legacy := *r.file
	legacy.WithRecords(nil)
	key, err := legacy.FileVerdict(r.ctx, r.src, "old", "", report())
	require.NoError(t, err)
	again, err := r.file.FileVerdict(r.ctx, r.src, "old", "", report())
	require.NoError(t, err)
	require.Equal(t, key, again)
	rows, err := r.store.Findings(r.ctx, r.src.ProjectID, []string{report()[0].FindingKey()}, model.FindingReview{})
	require.NoError(t, err)
	require.Empty(t, rows)
	fresh := []model.ReviewPoint{{What: "A different problem"}}
	appended, err := r.file.FileVerdict(r.ctx, r.src, "new", "", fresh)
	require.NoError(t, err)
	require.Equal(t, key, appended)
	tk, err := r.store.FindByKey(r.ctx, key)
	require.NoError(t, err)
	require.Contains(t, tk.Description, "A different problem")
	require.Len(t, tk.FiledPoints, 2)
}

func TestFindingRepeatedAndNew(t *testing.T) {
	r := findingsFor(t, false)
	key, err := r.file.FileVerdict(r.ctx, r.src, "v1", "", report())
	require.NoError(t, err)
	pts := append(report(), model.ReviewPoint{What: "Another problem"})
	dest, err := r.file.FileVerdict(r.ctx, r.src, "v2", "", pts)
	require.NoError(t, err)
	require.Equal(t, key, dest)
	require.Equal(t, key, pts[0].Destination)
	require.Equal(t, key, pts[1].Destination)
	tk, err := r.store.FindByKey(r.ctx, key)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(tk.Description, "Missing check"))
	require.Contains(t, tk.Description, "Another problem")
	require.Len(t, tk.FiledPoints, 2)
}
