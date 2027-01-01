package repofile_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task/model"
)

const sha = "0123456789abcdef0123456789abcdef01234567"

func link(path string) model.Link {
	return model.Link{Kind: model.LinkFile, ByPerson: "alice", URL: "https://github.com/Acme/app/blob/" + sha + "/" + path}
}

func key(path string) string { return "acme/app@" + sha + ":" + path }

// world is a sync of one task over mocks: the test says what each call answers.
type world struct {
	a     *repofile.Activity
	tk    *model.Task
	gh    *mocks.GitHub
	files *mocks.Files
	tasks *mocks.Tasks
	in    repofile.Input
}

func newWorld(t *testing.T, links ...model.Link) *world {
	t.Helper()
	tk := &model.Task{ID: bson.NewObjectID(), TenantID: "acme", ProjectID: bson.NewObjectID(), Links: links}
	w := &world{tk: tk, gh: mocks.NewGitHub(t), files: mocks.NewFiles(t), tasks: mocks.NewTasks(t),
		in: repofile.Input{TenantID: "acme", TaskID: tk.ID.Hex()}}
	w.a = &repofile.Activity{
		GitHub: w.gh, Tasks: w.tasks, Files: w.files, Log: zap.NewNop(),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil },
	}
	return w
}

// found has the task there at every look.
func (w *world) found() { w.tasks.EXPECT().FindByID(mock.Anything, w.tk.ID).Return(w.tk, nil) }

// serves answers the reads of these files; any other path is not there.
func (w *world) serves(files map[string]string) *mocks.GitHub_ReadAt_Call {
	return w.gh.EXPECT().ReadAt(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *ghinstall.Use, _, at, path string) (*repofile.Read, error) {
			data, ok := files[path]
			if !ok {
				return nil, repofile.Refuse("no such file")
			}
			return &repofile.Read{SHA: at, Blob: "blob-" + data, Data: []byte(data)}, nil
		})
}

// saved records what the sync saves, by path.
func (w *world) saved() (map[string]*repofile.File, *mocks.Files_Save_Call) {
	out := map[string]*repofile.File{}
	call := w.files.EXPECT().Save(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, f *repofile.File, _ []byte) error {
			out[f.Path] = f
			return nil
		})
	return out, call
}

// keeps expects Keep of the task n times and returns what each was given.
func (w *world) keeps(n int) *[][]string {
	kept := &[][]string{}
	w.files.EXPECT().Keep(mock.Anything, w.tk.ID, mock.Anything).
		RunAndReturn(func(_ context.Context, _ bson.ObjectID, links []string) error {
			*kept = append(*kept, links)
			return nil
		}).Times(n)
	return kept
}

// nothingStored has no file at the next n looks.
func (w *world) nothingStored(n int) {
	w.files.EXPECT().List(mock.Anything, w.tk.ID).Return(nil, nil).Times(n)
}
