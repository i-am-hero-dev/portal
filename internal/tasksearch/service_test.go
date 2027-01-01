package tasksearch_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasksearch"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/utc"
)

// tenantKey carries the caller's tenant through the context in these tests,
// standing in for the tenant filter the real storage applies.
type tenantKey struct{}

// asTenant is the context of tenant "a"; the fake store holds other tenants'
// tasks too, and they must never show up.
func asTenant() context.Context {
	return context.WithValue(context.Background(), tenantKey{}, "a")
}

// fakeStore holds tasks and projects of several tenants and answers only with
// those of the tenant in ctx, like the scoped services do.
type fakeStore struct {
	tasks       map[string][]*taskmodel.Task
	projects    map[string][]*projectmodel.Project
	byKeysCalls int
}

func (f *fakeStore) tenant(ctx context.Context) string {
	s, _ := ctx.Value(tenantKey{}).(string)
	return s
}

func (f *fakeStore) GetByKey(ctx context.Context, key string) (*taskmodel.Task, error) {
	for _, t := range f.tasks[f.tenant(ctx)] {
		if t.Key == key {
			return t, nil
		}
	}
	return nil, task.ErrTaskNotFound
}

// Candidates mirrors the storage: a task is a candidate when its stored
// words hold a short query stem exactly or start with a long one.
func (f *fakeStore) Candidates(ctx context.Context, q string) ([]*taskmodel.Task, error) {
	exact, prefixes := search.CandidateTerms(q)
	var out []*taskmodel.Task
	for _, t := range f.tasks[f.tenant(ctx)] {
		if hasTerm(search.IndexTokens(t), exact, prefixes) {
			out = append(out, t)
		}
	}
	return out, nil
}

func hasTerm(toks, exact, prefixes []string) bool {
	for _, tok := range toks {
		if slices.Contains(exact, tok) {
			return true
		}
		for _, p := range prefixes {
			if strings.HasPrefix(tok, p) {
				return true
			}
		}
	}
	return false
}

func (f *fakeStore) ByKeys(ctx context.Context, keys []string) ([]*taskmodel.Task, error) {
	f.byKeysCalls++
	var out []*taskmodel.Task
	for _, t := range f.tasks[f.tenant(ctx)] {
		if slices.Contains(keys, t.Key) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeStore) List(ctx context.Context) ([]*projectmodel.Project, error) {
	return f.projects[f.tenant(ctx)], nil
}

func newProject(key, area string) *projectmodel.Project {
	return &projectmodel.Project{ID: bson.NewObjectID(), Key: key, Area: area}
}

func newTask(p *projectmodel.Project, n int, title, status string) *taskmodel.Task {
	key := p.Key + "-" + map[int]string{1: "1", 2: "2", 520: "520"}[n]
	return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: key, Title: title, Status: status, CreatedAt: utc.Now()}
}

func service(f *fakeStore) *tasksearch.Service { return tasksearch.New(f, f, nil) }

func TestService_Find_KeyJumps(t *testing.T) {
	hero := newProject("HERO", "Work")
	tk := newTask(hero, 520, "Global search", taskmodel.StatusTodo)
	f := &fakeStore{tasks: map[string][]*taskmodel.Task{"a": {tk}}, projects: map[string][]*projectmodel.Project{"a": {hero}}}
	for _, q := range []string{"HERO-520", "hero-520", "  Hero-520 "} {
		out, err := service(f).Find(asTenant(), q)
		require.NoError(t, err)
		assert.Equal(t, tk.ID.Hex(), out.Jump, q)
	}
}

func TestService_Find_UnknownKeyFallsBackToWords(t *testing.T) {
	hero := newProject("HERO", "")
	f := &fakeStore{tasks: map[string][]*taskmodel.Task{"a": {newTask(hero, 1, "unrelated", taskmodel.StatusTodo)}}, projects: map[string][]*projectmodel.Project{"a": {hero}}}
	out, err := service(f).Find(asTenant(), "HERO-999")
	require.NoError(t, err)
	assert.Empty(t, out.Jump)
}

func TestService_Find_BareNumber(t *testing.T) {
	hero, home := newProject("HERO", "Work"), newProject("DEMO", "Home")
	h, o := newTask(hero, 520, "work task", taskmodel.StatusTodo), newTask(home, 520, "home task", taskmodel.StatusTodo)
	f := &fakeStore{tasks: map[string][]*taskmodel.Task{"a": {h, o}}, projects: map[string][]*projectmodel.Project{"a": {hero, home}}}

	focused := areascope.WithFocus(asTenant(), "Work")
	out, err := service(f).Find(focused, "520")
	require.NoError(t, err)
	assert.Equal(t, h.ID.Hex(), out.Jump, "focus on Work: the Work project's 520")

	out, err = service(f).Find(asTenant(), "520")
	require.NoError(t, err)
	assert.Empty(t, out.Jump, "no focus: ambiguous, listed")
	assert.Len(t, out.Hits, 2)
}

func TestService_Find_WordsOpenFirst(t *testing.T) {
	hero := newProject("HERO", "")
	done := newTask(hero, 1, "labelled sample done", taskmodel.StatusDone)
	open := newTask(hero, 2, "labelled sample open", taskmodel.StatusTodo)
	f := &fakeStore{tasks: map[string][]*taskmodel.Task{"a": {done, open}}, projects: map[string][]*projectmodel.Project{"a": {hero}}}
	out, err := service(f).Find(asTenant(), "labelled sample")
	require.NoError(t, err)
	require.Len(t, out.Hits, 2)
	assert.Equal(t, open.Key, out.Hits[0].Key)
	assert.True(t, out.Hits[0].Open)
	assert.Equal(t, done.Key, out.Hits[1].Key)
	assert.False(t, out.Hits[1].Open)
	assert.Equal(t, "HERO", out.Hits[0].ProjectKey)
}

func TestService_Find_OtherTenantNotListed(t *testing.T) {
	hero := newProject("HERO", "")
	other := newProject("HERO", "")
	mine := newTask(hero, 1, "labelled sample mine", taskmodel.StatusTodo)
	theirs := newTask(other, 2, "labelled sample theirs", taskmodel.StatusTodo)
	f := &fakeStore{
		tasks:    map[string][]*taskmodel.Task{"a": {mine}, "b": {theirs}},
		projects: map[string][]*projectmodel.Project{"a": {hero}, "b": {other}},
	}
	out, err := service(f).Find(asTenant(), "labelled sample")
	require.NoError(t, err)
	require.Len(t, out.Hits, 1)
	assert.Equal(t, mine.Key, out.Hits[0].Key)

	out, err = service(f).Find(asTenant(), "HERO-2")
	require.NoError(t, err)
	assert.Empty(t, out.Jump, "another tenant's key does not jump")
}

// A task whose project the caller cannot list (token areas) stays hidden even
// when the task lookup itself finds it.
func TestService_Find_HiddenProjectNotListed(t *testing.T) {
	visible, hidden := newProject("HERO", ""), newProject("DEMO", "")
	f := &fakeStore{
		tasks:    map[string][]*taskmodel.Task{"a": {newTask(visible, 1, "labelled sample", taskmodel.StatusTodo), newTask(hidden, 2, "labelled sample", taskmodel.StatusTodo)}},
		projects: map[string][]*projectmodel.Project{"a": {visible}},
	}
	out, err := service(f).Find(asTenant(), "labelled sample")
	require.NoError(t, err)
	require.Len(t, out.Hits, 1)
	out, err = service(f).Find(asTenant(), "DEMO-2")
	require.NoError(t, err)
	assert.Empty(t, out.Jump)
}

func TestService_Find_Validation(t *testing.T) {
	f := &fakeStore{}
	out, err := service(f).Find(asTenant(), "   ")
	require.NoError(t, err)
	assert.Empty(t, out.Hits)
	long := make([]rune, tasksearch.MaxQueryRunes+1)
	for i := range long {
		long[i] = 'a'
	}
	_, err = service(f).Find(asTenant(), string(long))
	require.Error(t, err)
}

// fakeSemantic answers Lookup from a fixed state.
type fakeSemantic struct {
	tasks   []*taskmodel.Task
	ready   bool
	pending string
}

func (f fakeSemantic) Lookup(context.Context, string) (tasks []*taskmodel.Task, ready bool, pending string) {
	return f.tasks, f.ready, f.pending
}

// While the meaning ranking is made, the word hits come at once and the
// outcome names the event key the page waits for.
func TestService_Find_MeaningPendingKeepsWordHits(t *testing.T) {
	p := newProject("DEMO", "")
	f := &fakeStore{
		tasks:    map[string][]*taskmodel.Task{"a": {newTask(p, 1, "deploy the release", taskmodel.StatusTodo)}},
		projects: map[string][]*projectmodel.Project{"a": {p}},
	}
	svc := tasksearch.New(f, f, fakeSemantic{pending: "0123456789abcdef01234567"})
	out, err := svc.Find(asTenant(), "deploy")
	require.NoError(t, err)
	require.Len(t, out.Hits, 1)
	assert.Equal(t, "0123456789abcdef01234567", out.Pending)
}

// A stored meaning ranking adds tasks the words alone do not find.
func TestService_Find_StoredMeaningAddsHits(t *testing.T) {
	p := newProject("DEMO", "")
	words := newTask(p, 1, "deploy the release", taskmodel.StatusTodo)
	meaning := newTask(p, 2, "ship version two", taskmodel.StatusTodo)
	f := &fakeStore{
		tasks:    map[string][]*taskmodel.Task{"a": {words, meaning}},
		projects: map[string][]*projectmodel.Project{"a": {p}},
	}
	svc := tasksearch.New(f, f, fakeSemantic{tasks: []*taskmodel.Task{meaning, words}, ready: true})
	out, err := svc.Find(asTenant(), "deploy")
	require.NoError(t, err)
	require.Len(t, out.Hits, 2)
	assert.Empty(t, out.Pending)
}

// A bare number is looked up in every visible project with one query.
func TestService_Find_NumberIsOneQuery(t *testing.T) {
	a, b := newProject("DEMO", ""), newProject("ACME", "")
	f := &fakeStore{
		tasks:    map[string][]*taskmodel.Task{"a": {newTask(a, 520, "x", taskmodel.StatusTodo), newTask(b, 520, "y", taskmodel.StatusTodo)}},
		projects: map[string][]*projectmodel.Project{"a": {a, b}},
	}
	out, err := service(f).Find(asTenant(), "520")
	require.NoError(t, err)
	assert.Len(t, out.Hits, 2)
	assert.Equal(t, 1, f.byKeysCalls)
}
