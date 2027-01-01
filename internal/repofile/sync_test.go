package repofile_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func TestSync_AnswersEachLinkOnce(t *testing.T) {
	w := newWorld(t, link("a.md"), link("gone.md"), model.Link{Kind: model.LinkDoc, URL: "https://example.com"})
	w.found()
	var asked []string
	var use *ghinstall.Use
	w.serves(map[string]string{"a.md": "# hi"}).Run(func(_ context.Context, u *ghinstall.Use, _, _, path string) {
		asked, use = append(asked, path), u
	}).Times(2)
	files, save := w.saved()
	save.Times(2)
	kept := w.keeps(3)
	w.nothingStored(1)
	told := 0
	w.a.Changed = func(string, string) { told++ }
	require.NoError(t, w.a.Sync(context.Background(), w.in))
	assert.True(t, files["a.md"].Ready())
	assert.Equal(t, repofile.KindMarkdown, files["a.md"].Kind)
	assert.Contains(t, files["a.md"].HTML, "<h3>hi</h3>")
	assert.Equal(t, "no such file", files["gone.md"].Problem)
	assert.Equal(t, "alice", use.PersonID, "read for the person who linked it")

	w.files.EXPECT().List(mock.Anything, w.tk.ID).Return([]*repofile.File{files["a.md"], files["gone.md"]}, nil).Once()
	require.NoError(t, w.a.Sync(context.Background(), w.in))
	assert.Equal(t, []string{"a.md", "gone.md"}, asked, "neither a copy nor a refusal is asked again")
	assert.Equal(t, 1, told)
	both := []string{key("a.md"), key("gone.md")}
	assert.Equal(t, [][]string{both, both, both}, *kept, "copies of other files are dropped, also after a read")
}

func TestSync_OnlyReposOfTheProject(t *testing.T) {
	w := newWorld(t, link("a.md"))
	w.found()
	files, save := w.saved()
	save.Once()
	w.keeps(2)
	w.nothingStored(1)
	w.a.Repos = func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/other"}, nil }
	require.NoError(t, w.a.Sync(context.Background(), w.in)) // GitHub is not asked
	assert.Contains(t, files["a.md"].Problem, "not connected to the project")
}

func TestSync_PlanCap(t *testing.T) {
	w := newWorld(t, link("a.md"))
	w.found()
	w.serves(map[string]string{"a.md": "x"}).Times(2)
	w.files.EXPECT().Has(mock.Anything, "blob-x").Return(false, nil).Times(2)
	files, save := w.saved()
	save.Once() // a passing fault is no answer
	w.keeps(3)
	w.nothingStored(2)
	w.a.CheckPlan = func(context.Context, int64) error { return errx.Forbidden("the plan is full") }
	require.NoError(t, w.a.Sync(context.Background(), w.in))
	assert.Equal(t, "the plan is full", files["a.md"].Problem)
	w.a.CheckPlan = func(context.Context, int64) error { return errors.New("mongo is down") }
	require.Error(t, w.a.Sync(context.Background(), w.in))
}

func TestSync_FaultIsTriedAgainThenGivenUp(t *testing.T) {
	w := newWorld(t, link("a.md"))
	w.found()
	w.gh.EXPECT().ReadAt(mock.Anything, mock.Anything, mock.Anything, mock.Anything, "a.md").Return(nil, errors.New("502")).Once()
	w.keeps(3)
	w.nothingStored(2)
	require.Error(t, w.a.Sync(context.Background(), w.in)) // nothing is saved
	files, save := w.saved()
	save.Once()
	require.NoError(t, w.a.GiveUp(context.Background(), w.in))
	assert.Contains(t, files["a.md"].Problem, "GitHub did not answer")
}

func TestSync_DeletedTask(t *testing.T) {
	w := newWorld(t)
	w.tasks.EXPECT().FindByID(mock.Anything, w.tk.ID).Return(nil, task.ErrTaskNotFound).Once()
	kept := w.keeps(1)
	require.NoError(t, w.a.Sync(context.Background(), w.in))
	assert.Equal(t, [][]string{nil}, *kept, "its files go")

	w = newWorld(t)
	ids := []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()}
	w.files.EXPECT().TaskIDs(mock.Anything).Return(ids, nil).Once()
	for _, id := range ids {
		w.tasks.EXPECT().FindByID(mock.Anything, id).Return(nil, task.ErrTaskNotFound).Once()
		w.files.EXPECT().Keep(mock.Anything, id, []string(nil)).Return(nil).Once() // a sweep takes every deleted task
	}
	require.NoError(t, w.a.Sync(context.Background(), repofile.Input{TenantID: "acme"}))

	w = newWorld(t, link("a.md"))
	w.files.EXPECT().TaskIDs(mock.Anything).Return([]bson.ObjectID{w.tk.ID}, nil).Once()
	w.found()
	require.NoError(t, w.a.Sync(context.Background(), repofile.Input{TenantID: "acme"})) // and no other
}
