//go:build night

package runnercli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A hosted Claude session gets the clones and the prompt that Codex gets.
func TestReviewFolder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"points":["DEMO-2: a finding"],"found":1}`))
	}))
	defer srv.Close()
	repo := gitRepo(t)
	changeFile(t, repo)
	sha := run(t, repo, "rev-parse", "main")
	l := &Loop{Hub: NewClient(srv.URL, "paired"), Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/shop": repo}}, Log: zap.NewNop(), Beat: time.Second}
	r := &proto.Run{
		ID: bson.NewObjectID().Hex(), LeaseEpoch: 3, Mode: model.ModeAuto, Pipeline: keeperPipeline, TaskKey: "DEMO-1", TaskData: "round the prices",
		Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: sha, ReviewModel: "claude-sonnet-5-6",
	}
	for range 2 { // a second try finds what the first one left
		dir, err := l.hostedFolder(proto.WithLeaseEpoch(t.Context(), 3), r)
		require.NoError(t, err)
		require.Equal(t, filepath.Join(l.Cfg.DataDir, "runs", r.ID), dir)
		require.Equal(t, sha, run(t, filepath.Join(dir, "acme__shop"), "rev-parse", "HEAD"))
		prompt, err := os.ReadFile(filepath.Join(dir, model.ReviewPromptFile)) //nolint:gosec // the test's own folder
		require.NoError(t, err)
		require.Contains(t, string(prompt), "review_task")
		require.Contains(t, string(prompt), sha)
		require.Contains(t, string(prompt), "round the prices")
		require.Contains(t, string(prompt), "> DEMO-2: a finding")
		require.Equal(t, &model.PastPoints{Found: 1, Given: 1}, r.ReviewPast.Counts())
		r.ReviewPast = proto.PastAnswer{}
	}
	r.ReviewModel = "--model"
	_, err := l.hostedFolder(t.Context(), r)
	require.ErrorContains(t, err, "bad review")

	gone := *r
	gone.ID, gone.ReviewModel, gone.Repos = bson.NewObjectID().Hex(), "claude-sonnet-5-6", []string{"acme/none"}
	_, err = l.hostedFolder(proto.WithLeaseEpoch(t.Context(), 3), &gone)
	require.Error(t, err)
	require.NoDirExists(t, filepath.Join(l.Cfg.DataDir, "runs", gone.ID))
}
