package refresh_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/github"
	"iamhero.dev/internal/github/githubtest"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/faults"
)

// tagsOf is GitHub with the tags of acme/app. Each tag made starts a run.
type tagsOf struct {
	t     *testing.T
	there map[string]bool
	made  int
}

const refsPath = "/repos/acme/app/git/refs"

func (g *tagsOf) answer(r *http.Request) *http.Response {
	switch r.Method {
	case http.MethodPost:
		require.Equal(g.t, refsPath, r.URL.Path)
		var in struct{ Ref string }
		require.NoError(g.t, json.NewDecoder(r.Body).Decode(&in))
		if g.there[in.Ref] {
			return githubtest.JSON(http.StatusUnprocessableEntity, `{"message":"Reference already exists"}`)
		}
		g.there[in.Ref] = true
		g.made++
		return githubtest.JSON(http.StatusCreated, `{}`)
	case http.MethodDelete:
		ref := "refs" + strings.TrimPrefix(r.URL.Path, refsPath)
		if !g.there[ref] {
			return githubtest.JSON(http.StatusUnprocessableEntity, `{"message":"Reference does not exist"}`)
		}
		delete(g.there, ref)
		return githubtest.JSON(http.StatusNoContent, ``)
	}
	g.t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
	return githubtest.JSON(http.StatusNotFound, `{}`)
}

// tagsOnGitHub is the real client of GitHub over those tags.
func tagsOnGitHub(t *testing.T) (github.ReleaseAPI, *tagsOf, *faults.Transport) {
	gh := &tagsOf{t: t, there: map[string]bool{}}
	app, calls := githubtest.App(t, gh.answer)
	return github.ReleaseAPI{App: app}, gh, calls
}

// tagStep reads with the real client; a saved step takes the place of last.
func tagStep(t *testing.T, r *records, main *mainBranch, a acting, last *model.Step) *model.Step {
	t.Helper()
	if last != nil {
		a.kept = ofA(*last)
	}
	line, saved := a.run(t, *r, main)
	r.line = line
	if len(saved) == 0 {
		return last
	}
	require.Len(t, saved, 1)
	return &saved[0]
}

// GitHub made the tag and its answer was lost. The next read finds the tag there:
// it is not made twice, and the state says that it was put.
func TestTag_TheAnswerOfGitHubIsLost(t *testing.T) {
	api, gh, calls := tagsOnGitHub(t)
	r, main := reviewed()
	read := acting{tagger: api}
	post := faults.Call(http.MethodPost, refsPath)
	calls.LoseAnswer(1, post)
	st := tagStep(t, &r, main, read, nil)
	assert.Equal(t, 1, gh.made)
	require.True(t, st.Failed, "nobody knows yet")
	st = tagStep(t, &r, main, read, st)
	assert.Equal(t, 1, gh.made, "not made twice")
	assert.False(t, st.Failed)

	// Later the tag is put again, and each of the two calls loses its answer once.
	st.At = st.At.Add(-91 * time.Minute)
	calls.LoseAnswer(1, faults.Call(http.MethodDelete, refsPath+"/tags/release/"+sha("a")))
	st = tagStep(t, &r, main, read, st)
	require.True(t, st.Failed)
	assert.Empty(t, gh.there, "the old one is gone")
	calls.LoseAnswer(1, post)
	st = tagStep(t, &r, main, read, st)
	require.True(t, st.Failed)
	st = tagStep(t, &r, main, read, st)
	assert.Equal(t, 2, gh.made, "one new run")
	assert.False(t, st.Failed)
}

// GitHub has the tag, and storing that fails or its answer is lost. The next read
// records it and makes no second tag.
func TestTag_TheWriteAfterTheTagFails(t *testing.T) {
	for name, stored := range map[string]bool{"not stored": false, "stored, but nobody knows": true} {
		t.Run(name, func(t *testing.T) {
			api, gh, _ := tagsOnGitHub(t)
			r, main := reviewed()
			line, saved := acting{tagger: api, saveFail: faults.ErrInjected}.run(t, r, main)
			r.line = line
			require.Len(t, saved, 1)
			assert.Equal(t, 1, gh.made)
			var kept *model.Step
			if stored {
				kept = &saved[0]
			}
			st := tagStep(t, &r, main, acting{tagger: api}, kept)
			assert.Equal(t, 1, gh.made)
			require.NotNil(t, st)
			assert.False(t, st.Failed)
		})
	}
}

// The waiter stops right after GitHub made the tag, with its answer or without.
func TestTag_StoppedAfterTheTagIsMade(t *testing.T) {
	for _, lost := range []bool{false, true} {
		api, gh, calls := tagsOnGitHub(t)
		r, main := reviewed()
		post := faults.Call(http.MethodPost, refsPath)
		ctx, stop := faults.CancelAfter(t, context.Background(), 1)
		calls.After(1, post, stop)
		if lost {
			calls.LoseAnswer(1, post)
		}
		st := tagStep(t, &r, main, acting{ctx: ctx, tagger: api}, nil)
		require.Error(t, ctx.Err())
		assert.Equal(t, lost, st.Failed, "stored all the same")
		st = tagStep(t, &r, main, acting{tagger: api}, st)
		assert.Equal(t, 1, gh.made)
		assert.False(t, st.Failed)
	}
}
