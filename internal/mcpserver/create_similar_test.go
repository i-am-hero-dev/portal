package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func TestCreateSimilarity(t *testing.T) {
	id := bson.NewObjectID()
	in := taskmodel.Task{ProjectID: id, Title: "Checkout refuses PR #42 with the newest price list sent it back while the newest price list is ok"}
	for _, tc := range []struct {
		title, description, status string
		want                       bool
	}{
		{"Checkout reports an earlier list as a new rejection while the replacement PR price awaits approval", "PR #42", "hold", true},
		{"Checkout reports an earlier list as a new rejection while the replacement PR price awaits approval", "PR #421", "todo", false},
		{"Checkout reports an earlier list as a new rejection although the replacement PR price awaits approval", "PR #42", "hold", true},
		{"PR #42 has broken tests", "", "todo", false},
		{in.Title, "", "done", false},
		{in.Title, "", "cancelled", false},
		{in.Title, "", "review", true},
		{"Fix review", "", "todo", false},
		{"Invoices 12 5 2026 40 list export", "", "todo", false},
	} {
		c := &taskmodel.Task{ProjectID: id, Title: tc.title, Description: tc.description, Status: tc.status}
		require.Equal(t, tc.want, len(similarOpen(&in, []*taskmodel.Task{c}, nil)) > 0, tc.title)
		c.ProjectID = bson.NewObjectID()
		require.Empty(t, similarOpen(&in, []*taskmodel.Task{c}, nil))
	}
}

func TestSeparateTask(t *testing.T) {
	matches := []*taskmodel.Task{{Key: "DEMO-1", Title: "Fix login redirect"}}
	in := CreateTaskIn{}
	_, err := separateTask(&in, matches, "body")
	require.ErrorContains(t, err, "DEMO-1")
	require.ErrorContains(t, err, "Fix login redirect")
	in.SeparateFrom = []string{"DEMO-1"}
	in.SeparateReason = "   "
	_, err = separateTask(&in, matches, "body")
	require.Error(t, err)
	in.SeparateReason = "Only the mobile flow is affected"
	got, err := separateTask(&in, matches, "body")
	require.NoError(t, err)
	require.Contains(t, got, "body")
	require.Contains(t, got, "DEMO-1")
	require.Contains(t, got, in.SeparateReason)
	_, err = separateTask(&in, append(matches, &taskmodel.Task{Key: "DEMO-2"}), "body")
	require.Error(t, err)
}

func TestCreateTask_SimilarBeforeWrite(t *testing.T) {
	id := bson.NewObjectID()
	svc := mocks.NewService(t)
	s := &Server{cfg: Config{Tasks: svc, Projects: Listing(t, &projectmodel.Project{ID: id, Key: "DEMO"})}}
	ctx := tenant.Set(t.Context(), "alice")
	in := CreateTaskIn{ProjectKey: "DEMO", Title: "Fix login redirect"}
	match := &taskmodel.Task{Key: "DEMO-1", Title: in.Title, ProjectID: id, Status: "hold"}
	svc.EXPECT().WorkingSet(mock.Anything, mock.Anything).Return([]*taskmodel.Task{match}, nil).Twice()
	_, _, err := s.createTask(ctx, nil, in)
	require.ErrorContains(t, err, "similar open work: [DEMO-1]")
	svc.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	stop := errors.New("reached storage")
	noAccess := tokenhandlers.WithToken(ctx, &tokenmodel.Token{})
	_, _, err = s.createTask(noAccess, nil, in)
	require.Error(t, err)
	require.NotContains(t, err.Error(), match.Key)
	require.NotContains(t, err.Error(), match.Title)
	in.SeparateFrom = []string{match.Key}
	in.SeparateReason = "Only mobile clients fail"
	svc.EXPECT().Create(mock.Anything, mock.MatchedBy(func(x *task.CreateInput) bool {
		return x.Description == "Separate from DEMO-1: Only mobile clients fail"
	})).Return(nil, stop).Once()
	_, _, err = s.createTask(ctx, nil, in)
	require.ErrorIs(t, err, stop)
}

func BenchmarkSimilarOpen(b *testing.B) {
	draft := &taskmodel.Task{Title: "PR #42 needs a fresh review after conflict resolution"}
	pool := make([]*taskmodel.Task, 300)
	for i := range pool {
		pool[i] = &taskmodel.Task{Title: "Retry the review after another push", Description: strings.Repeat("Check PR #57. ", 300)}
	}
	for b.Loop() {
		similarOpen(draft, pool, nil)
	}
}

func TestCreateTask_LookupFailure(t *testing.T) {
	id := bson.NewObjectID()
	ctx := tenant.Set(t.Context(), "alice")
	in := CreateTaskIn{ProjectKey: "DEMO", Title: "Fix login redirect"}
	for _, name := range []string{"timeout", "unavailable", "cancelled", "override"} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewService(t)
			s := &Server{cfg: Config{Tasks: svc, Projects: Listing(t, &projectmodel.Project{ID: id, Key: "DEMO"})}}
			core, logs := observer.New(zap.WarnLevel)
			s.cfg.Logger = zap.New(core)
			parent, cancel := context.WithCancel(ctx)
			defer cancel()
			input := in
			if name == "override" {
				input.SeparateFrom = []string{"DEMO-1"}
				input.SeparateReason = "different flow"
			}
			svc.EXPECT().WorkingSet(mock.Anything, mock.Anything).RunAndReturn(func(q context.Context, _ time.Time) ([]*taskmodel.Task, error) {
				_, bounded := q.Deadline()
				require.True(t, bounded)
				switch name {
				case "timeout":
					<-q.Done()
					return nil, q.Err()
				case "cancelled":
					cancel()
				}
				return nil, errors.New("database unavailable")
			}).Once()
			if name == "cancelled" || name == "override" {
				_, _, err := s.createTask(parent, nil, input)
				require.Error(t, err)
				svc.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
				return
			}
			created := &taskmodel.Task{ProjectID: id, Key: "DEMO-2", Title: in.Title}
			svc.EXPECT().Create(mock.Anything, mock.Anything).Return(created, nil).Once()
			svc.EXPECT().GetByKey(mock.Anything, created.Key).Return(created, nil).Once()
			_, out, err := s.createTask(parent, nil, input)
			require.NoError(t, err)
			require.Equal(t, created.Key, out.Task.Key)
			require.NotEmpty(t, out.DuplicateWarning)
			require.Equal(t, 1, logs.Len())
			fields := logs.All()[0].ContextMap()
			require.Equal(t, "DEMO", fields["project"])
			require.Contains(t, fields, "elapsed")
			if name == "unavailable" {
				require.Equal(t, "database unavailable", fields["error"])
			}
			if name == "timeout" {
				require.Equal(t, "timeout", fields["reason"])
				require.Contains(t, out.DuplicateWarning, "timeout")
			}
		})
	}
}

func TestCreateTask_CandidateCap(t *testing.T) {
	draft := &taskmodel.Task{ProjectID: bson.NewObjectID(), Title: "Fix login redirect", Description: "common words in a long description"}
	q := mocks.NewSearchQueries(t)
	var pool []*taskmodel.Task
	s := &Server{cfg: Config{SearchQueries: q}}
	for range task.MaxSearchCandidates {
		pool = append(pool, &taskmodel.Task{ProjectID: draft.ProjectID, Title: "Login window"})
	}
	q.EXPECT().OpenCandidates(mock.Anything, draft.ProjectID, draft.Title).Return(pool, nil).Twice()
	core, logs := observer.New(zap.InfoLevel)
	s.cfg.Logger = zap.New(core)
	_, warning, err := s.checkSimilar(t.Context(), &CreateTaskIn{}, draft, nil)
	require.NoError(t, err)
	require.Contains(t, warning, "limit")
	pool[0].Title = draft.Title
	pool[0].Key = "DEMO-42"
	_, _, err = s.checkSimilar(t.Context(), &CreateTaskIn{}, draft, nil)
	require.ErrorContains(t, err, "DEMO-42")
	require.EqualValues(t, task.MaxSearchCandidates, logs.FilterMessage("duplicate check read").All()[0].ContextMap()["candidates"])
}

func TestCreateTask_DuplicateCacheChange(t *testing.T) {
	project := bson.NewObjectID()
	parent := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: project, Key: "DEMO-1"}
	existing := &taskmodel.Task{ProjectID: project, ParentTaskID: &parent.ID, Key: "DEMO-2", Status: "in_progress", Title: "Imports on builder: the shared product image cache gets 12 GB instead of 5, so a catalog run stops downloading every picture again"}
	for _, title := range []string{existing.Title, "Raise the product image cache on builder from 5 to 12 GB",
		"Increase the builder image cache for product runs to 12 GB"} {
		svc := mocks.NewService(t)
		svc.EXPECT().GetByKey(mock.Anything, parent.Key).Return(parent, nil).Once()
		queries := mocks.NewSearchQueries(t)
		queries.EXPECT().OpenCandidates(mock.Anything, project, title).Return([]*taskmodel.Task{existing}, nil).Once()
		s := &Server{cfg: Config{Tasks: svc, SearchQueries: queries, Projects: Listing(t, &projectmodel.Project{ID: project, Key: "DEMO"})}}
		_, _, err := s.createTask(tenant.Set(t.Context(), "alice"), nil, CreateTaskIn{ProjectKey: "DEMO", ParentKey: parent.Key, Title: title})
		require.ErrorContains(t, err, existing.Key)
		svc.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	}
	require.Empty(t, similarOpen(&taskmodel.Task{ProjectID: project, Title: "Sample: the gift card page has the wrong margin"}, []*taskmodel.Task{existing}, nil))
}
