package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// knownRepos is the delivery record of a task.
type knownRepos struct {
	task.CommitStates
	repos map[string]string
	err   error
}

func (k knownRepos) CommitRepos(context.Context, bson.ObjectID) (map[string]string, error) {
	return k.repos, k.err
}

// A verdict keeps the repo of the commit that it was asked for. Without one it is saved too.
func TestCreateReview_KeepsTheRepo(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	id := bson.NewObjectID()
	linked := &model.Comment{Report: &model.Report{Commits: []model.CommitRef{{SHA: sha, URL: "https://github.com/acme/ui/commit/" + sha}}}}
	for name, c := range map[string]struct {
		known knownRepos
		said  []*model.Comment
		sha   string
		has   string // of an automatic review
		want  string
	}{
		"of the pull request":        {known: knownRepos{repos: map[string]string{sha: "Acme/API"}}, said: []*model.Comment{linked}, sha: sha, want: "acme/api"},
		"of the link in a report":    {said: []*model.Comment{linked}, sha: sha, want: "acme/ui"},
		"an automatic review has it": {known: knownRepos{err: errors.New("away")}, sha: sha, has: "acme/web", want: "acme/web"},
		"nobody knows the commit":    {known: knownRepos{repos: map[string]string{"2222": "acme/api"}}, sha: sha},
		"a review of no commit":      {known: knownRepos{repos: map[string]string{sha: "acme/api"}}},
		"the record cannot be read":  {known: knownRepos{err: errors.New("away")}, said: []*model.Comment{linked}, sha: sha},
	} {
		t.Run(name, func(t *testing.T) {
			var saved *model.Comment
			svc, _ := newCommentTestService(t, &mockCommentStorage{
				createFn:     func(_ context.Context, in *model.Comment) error { saved = in; return nil },
				findByTaskFn: func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return c.said, nil },
			}, &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*model.Task, error) { return &model.Task{ID: id}, nil }})
			svc.SetCommitStates(c.known)
			_, err := svc.CreateReview(commentTestCtx(), id.Hex(), &model.Review{Verdict: model.ReviewOK, Summary: "Fine.", AskedSHA: c.sha, Repo: c.has})
			require.NoError(t, err)
			assert.Equal(t, c.want, saved.Review.Repo)
		})
	}
}

func TestCreateReview_LongNits(t *testing.T) {
	id := bson.NewObjectID()
	const sha = "a1b2c3d4"
	r := &model.Review{Verdict: model.ReviewBack, Summary: "Read", Repo: "acme/api",
		Points: []model.ReviewPoint{{Severity: model.SeverityShould, What: strings.Repeat("x", 499)}}}
	for range 19 {
		r.Points = append(r.Points, model.ReviewPoint{Severity: model.SeverityNit, Where: "a_very_long_file_name.go", What: strings.Repeat("я", 499)})
	}
	require.NoError(t, r.Normalize())
	require.True(t, r.StandsBeside([]*model.Comment{{AuthorID: "t#codex-1", Review: &model.Review{Verdict: model.ReviewOK, SHA: sha}}}, sha, ""))
	require.Greater(t, len([]rune(r.Markdown())), model.MaxCommentBodyLength)
	r.FollowUpTask = "DEMO-2"
	require.LessOrEqual(t, len([]rune(r.Markdown())), model.MaxCommentBodyLength)
	svc, _ := newCommentTestService(t, &mockCommentStorage{
		createFn: func(_ context.Context, in *model.Comment) error {
			require.Len(t, in.Review.FollowUps, 20)
			require.Equal(t, strings.Repeat("я", 499), in.Review.FollowUps[19].What)
			return nil
		},
	}, &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*model.Task, error) { return &model.Task{ID: id}, nil }})
	got, err := svc.CreateReview(commentTestCtx(), id.Hex(), r)
	require.NoError(t, err)
	require.Contains(t, got.Body, "19 nits")
	require.Contains(t, got.Body, "Follow-ups (work in DEMO-2, nits stay here), no reason to send this task back:")
	require.Contains(t, got.Body, "1 more finding is on the review card.")
	require.Equal(t, 19, strings.Count(got.Body, "[nit]"))
}
