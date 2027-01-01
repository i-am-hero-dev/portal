//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"golang.org/x/sync/errgroup"

	deliverymodel "iamhero.dev/internal/delivery/model"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/release/handlers"
	"iamhero.dev/internal/release/service"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/tenant"
)

// The release row of the task page over HTTP, as the access log sees it, with 44
// commits after production (a usual day), 150 (the most seen so far) and 400 (near
// model.MaxCommits). It bounds the queries, and up to 150 commits the time: ten
// requests in a row take rowBudget each on average. With 400 the time is only
// printed. RELEASE_ROW_ROUNDS=300 measures more requests.
//
// The same for a press of Approve there, with the row it draws. It reads the release
// once, so it costs the row and the write; Temporal is not waited for.
func TestTaskRow_WithALongLine(t *testing.T) {
	for _, n := range []int{44, fullDay, 400} {
		s := newSpeedSite(t, n)
		id := s.longLine(n).Hex()
		t.Run("the row "+strconv.Itoa(n), func(t *testing.T) {
			s.rowSpeed(t, n, 12, func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/tasks/"+id+"/release", http.NoBody)
			})
		})
		t.Run("approve "+strconv.Itoa(n), func(t *testing.T) {
			s.rowSpeed(t, n, 13, func() *http.Request {
				form := url.Values{"kind": {"approval"}, "sha": {fmt.Sprintf("%040x", 1+1<<20)}, "covers": {"task"}}
				r := httptest.NewRequest(http.MethodPost, "/tasks/"+id+"/release/marks", strings.NewReader(form.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			})
		})
	}
}

// rowBudget is what a page may take on the server.
const (
	rowBudget = 80 * time.Millisecond
	rowRun    = 10
	fullDay   = 150 // commits
)

func (s *speedSite) rowSpeed(t *testing.T, n int, ops int64, request func() *http.Request) {
	rounds, _ := strconv.Atoi(os.Getenv("RELEASE_ROW_ROUNDS"))
	s.cfg.Refresh = func(context.Context, string) error { t.Error("the request waited for Temporal"); return nil }
	later := 0
	s.cfg.RefreshLater = func(context.Context, string) { later++ }
	svc, err := service.New(s.cfg, "")
	require.NoError(t, err)
	core, logs := observer.New(zap.InfoLevel)
	app := s.rowApp(svc, zap.New(core))
	var took, mongo []time.Duration
	var ran int64
	ask := func() {
		resp, terr := app.Test(request(), dockertool.RequestLimit)
		require.NoError(t, terr)
		body, rerr := io.ReadAll(resp.Body)
		require.NoError(t, rerr)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		require.Contains(t, string(body), "feat: part 1 ")
		line := logs.TakeAll()[0].ContextMap()
		require.LessOrEqual(t, line["mongo_ops"], ops, "no query per commit")
		ran = line["mongo_ops"].(int64)
		took, mongo = append(took, line["latency"].(time.Duration)), append(mongo, line["mongo"].(time.Duration))
	}
	for range 5 { // the first ones open connections
		ask()
	}
	took, mongo = nil, nil
	if n <= fullDay {
		dockertool.WithinBudget(t, rowRun*rowBudget, func() {
			for range rowRun {
				ask()
			}
		})
	}
	for range max(rounds, 10) {
		ask()
	}
	slices.Sort(took)
	slices.Sort(mongo)
	t.Logf("%d commits, %d requests: latency median %s, p95 %s; mongo (summed) median %s in %d operations; reads started later: %d", n, len(took), took[len(took)/2], took[len(took)*95/100], mongo[len(mongo)/2], ran, later)
}

// rowApp serves the release row to Alice, with the access log.
func (s *speedSite) rowApp(svc *service.Service, log *zap.Logger) *fiber.App {
	app := fiber.New()
	app.Use(fiberzap.New(log, nil))
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(actor.Set(tenant.Set(c.Context(), "alice"), actor.Actor{ID: "alice", Type: actor.TypeUser, Name: "Alice"}))
		return c.Next()
	})
	handlers.NewTask(svc, rowTasks{s.tasks}, rowRecords{s.records, nil}).RegisterRoutes(app)
	return app
}

type rowTasks struct{ store *taskstore.MongoStorage }

func (r rowTasks) GetByID(ctx context.Context, id string) (*taskmodel.Task, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	return r.store.FindByID(ctx, oid)
}

// rowRecords reads; nothing here puts a pull request on hold.
type rowRecords struct {
	store *deliverystore.Mongo
	handlers.Records
}

func (r rowRecords) Get(ctx context.Context, id bson.ObjectID) (*deliverymodel.Delivery, error) {
	return r.store.Find(ctx, id)
}

// longLine puts n commits on main, each of its own task with a pull request and four
// verdicts, next to as many tasks that are live. It returns the first task.
func (s *speedSite) longLine(n int) bson.ObjectID {
	s.deployed("acme/app", "0")
	text := strings.Repeat("What it is about, and how it is done. ", 80)
	made := make([]bson.ObjectID, 2*n+1)
	var g errgroup.Group
	g.SetLimit(16) // thousands of writes
	for i := 1; i <= 2*n; i++ {
		g.Go(func() (err error) {
			made[i], err = s.part(i, text)
			return err
		})
		if i <= n {
			s.add(partOf(i))
		}
	}
	require.NoError(s.t, g.Wait())
	s.answer()
	return made[1]
}

// partOf is the merge commit of a task and its title.
func partOf(i int) (commit, title string) {
	return fmt.Sprintf("%040x", i+1<<20), fmt.Sprintf("feat: part %d (DEMO-%d) (#%d)", i, i, i)
}

// part stores one task with its pull request and its verdicts.
func (s *speedSite) part(i int, text string) (bson.ObjectID, error) {
	commit, title := partOf(i)
	key := "DEMO-" + strconv.Itoa(i)
	tk := &taskmodel.Task{Key: key, TenantID: "alice", ProjectID: s.project, Title: "part", Description: text}
	if err := s.tasks.Create(s.ctx, tk); err != nil {
		return tk.ID, err
	}
	head := fmt.Sprintf("%040x", i+1<<24)
	pr := deliverymodel.PR{Repo: "acme/app", Number: i, Title: title, State: deliverymodel.PRMerged, Branch: "hero/" + key, MergeSHA: commit, HeadSHA: head}
	d := &deliverymodel.Delivery{TaskID: tk.ID, TaskKey: key, ProjectID: s.project, PRs: []deliverymodel.PR{pr}}
	for k := range 12 {
		d.Commits = append(d.Commits, deliverymodel.Commit{Repo: "acme/app", SHA: fmt.Sprintf("%040x", i<<8+k+1<<28), Title: title, URL: "https://github.com/acme/app/commit/" + head})
	}
	d.Commits = append(d.Commits, deliverymodel.Commit{Repo: "acme/app", SHA: commit, Title: title, OnDefault: true})
	if err := s.records.Save(s.ctx, d); err != nil {
		return tk.ID, err
	}
	for k := range 4 {
		verdict := taskmodel.ReviewOK
		if k < 3 && i%3 == 0 {
			verdict = taskmodel.ReviewBack
		}
		c := &taskmodel.Comment{TenantID: "alice", TaskID: tk.ID, Type: taskmodel.CommentReview, AuthorID: "tok#codex-1", Body: text, Review: &taskmodel.Review{Verdict: verdict, SHA: head, Summary: text}}
		if err := s.notes.Create(s.ctx, c); err != nil {
			return tk.ID, err
		}
	}
	return tk.ID, nil
}
