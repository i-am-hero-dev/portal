package handlers_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	qamodel "iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func (w *qaWalk) lands(repo string) {
	w.landed = append(w.landed, deliverymodel.Commit{Repo: repo, SHA: qaSecond, OnDefault: true, At: utc.Now().Add(time.Minute)})
}

func TestQARounds_AReplacedBuild(t *testing.T) {
	for name, c := range map[string]struct {
		sha, repo string
		code      int
		reason    string
	}{
		"built at another commit":       {qaSecond, "", http.StatusConflict, "the app was built at " + qaSecond},
		"a newer commit landed":         {qaFirst, "acme/shop", http.StatusConflict, "a newer commit of the epic, " + qaSecond},
		"a newer one, but another repo": {qaFirst, "acme/site", http.StatusNoContent, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := newQAWalk(t)
			r, _ := w.lease(t)
			if c.repo != "" {
				w.lands(c.repo)
			}
			for range 2 {
				code, body := w.post(t, r, qaResult(c.sha, qaFound(qamodel.KindDefect, "owner", "S1", "empty-title")))
				require.Equal(t, c.code, code, body)
				assert.Contains(t, body, c.reason)
			}
			got := w.stored(t, r)
			if c.reason == "" {
				assert.Equal(t, qamodel.StateFound, got.State)
				return
			}
			assert.Equal(t, qamodel.StateStale, got.State)
			assert.Contains(t, got.Reason, c.reason)
			assert.Empty(t, got.Findings)
		})
	}
}

func TestQARounds_AFaultCanBePutRight(t *testing.T) {
	for state, fs := range map[string][]qamodel.Finding{qamodel.StatePassed: nil, qamodel.StateFound: {qaFound(qamodel.KindDefect, "owner", "S1", "empty-title")}} {
		t.Run(state, func(t *testing.T) {
			w := newQAWalk(t)
			r, _ := w.lease(t)
			noRole, noCommit := qaResult(qaFirst, fs...), qaResult("", fs...)
			noRole.Walked = noRole.Walked[:1]
			for want, res := range map[string]*qamodel.Result{"nothing was walked as the role member": noRole, "the commit must be the full id": noCommit} {
				code, body := w.post(t, r, res)
				require.Equal(t, http.StatusUnprocessableEntity, code)
				assert.Contains(t, body, want)
				assert.Equal(t, qamodel.StateWalking, w.stored(t, r).State)
			}
			code, body := w.post(t, r, qaResult(qaFirst, fs...))
			require.Equal(t, http.StatusNoContent, code, body)
			assert.Equal(t, state, w.stored(t, r).State)
		})
	}
}

func TestQARounds_AGapNeedsItsQuestion(t *testing.T) {
	w := newQAWalk(t)
	r, run := w.lease(t)
	assert.Contains(t, run.TaskData, "one question is one decision")
	with := func(kind, question, proposal string) *qamodel.Result {
		f := qaFound(kind, "member", "S2", "sort-order")
		f.Question, f.Proposal = question, proposal
		return qaResult(qaFirst, f)
	}
	most := strings.Repeat("ї", 300)
	for _, c := range []struct {
		field string
		res   *qamodel.Result
	}{
		{"question", with(qamodel.KindGap, "", "By name.")},
		{"proposal", with(qamodel.KindGap, "Which order?", "")},
		{"question", with(qamodel.KindGap, most+"?", "By name.")},
		{"proposal", with(qamodel.KindGap, "Which order?", most+".")},
		{"proposal", with(qamodel.KindDefect, "", "By name.")},
	} {
		code, body := w.post(t, r, c.res)
		require.Equal(t, http.StatusUnprocessableEntity, code, body)
		assert.Contains(t, body, c.field)
		assert.Equal(t, qamodel.StateWalking, w.stored(t, r).State)
	}
	code, body := w.post(t, r, with(qamodel.KindGap, most, most))
	require.Equal(t, http.StatusNoContent, code, body)
	got := w.stored(t, r).Findings
	require.Len(t, got, 1)
	assert.Equal(t, []string{most, most}, []string{got[0].Question, got[0].Proposal})
}

func TestQARounds_NotRunNeedsNoCommit(t *testing.T) {
	for _, sha := range []string{"", qaSecond} {
		w := newQAWalk(t)
		r, _ := w.lease(t)
		w.lands("acme/shop")
		code, body := w.post(t, r, &qamodel.Result{NotRun: "the app did not start", Commit: sha})
		require.Equal(t, http.StatusNoContent, code, body)
		got := w.stored(t, r)
		assert.Equal(t, qamodel.StateNotRun, got.State)
		assert.Equal(t, "the app did not start", got.Reason)
	}
}

// The runner has no account for a role: that is no pass, and the epic stays as it is.
func TestQARounds_NotRunThroughTheEndpoint(t *testing.T) {
	w := newQAWalk(t)
	r, _ := w.lease(t)
	code, body := w.post(t, r, &qamodel.Result{NotRun: " member could not sign in "})
	require.Equal(t, http.StatusNoContent, code, body)
	got := w.stored(t, r)
	assert.Equal(t, qamodel.StateNotRun, got.State)
	assert.Equal(t, "member could not sign in", got.Reason)
	assert.False(t, got.Checked())
	assert.Equal(t, taskmodel.StatusReview, w.epic.Status)
}
