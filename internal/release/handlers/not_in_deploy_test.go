package handlers_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The card and the row of the task page say that the deploy leaves a commit out.
func TestCard_NamesACommitThatTheDeployDoesNotShip(t *testing.T) {
	r, path := newTaskRig()
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, "NOT IN THIS DEPLOY")
	r.st.Line.Commits[1].NotInDeploy = "ci, runner"
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Equal(t, 1, strings.Count(html, ">NOT IN THIS DEPLOY: CI, RUNNER ONLY<"))

	card, path := newRig("x")
	card.st.Line.Commits[0].NotInDeploy = "runner"
	_, html = card.do(t, http.MethodGet, path, nil)
	assert.Equal(t, 1, strings.Count(html, ">NOT IN THIS DEPLOY: RUNNER ONLY<"))
}
