package handlers_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

func TestCard_SaysWhereTheChecksMustHavePassed(t *testing.T) {
	for from, selected := range map[string]string{"": "main", model.ChecksFromMain: "main", model.ChecksFromPull: "pull_request"} {
		r := &rig{p: &projectmodel.Project{ID: bson.NewObjectID()}, st: &release.State{Line: &model.Line{Production: "0", Base: "0", Checks: []string{"build"}, ChecksFrom: from}}}
		_, html := r.do(t, http.MethodGet, "/projects/"+r.p.ID.Hex()+"/release", nil)
		assert.Contains(t, html, `<option value="`+selected+`" selected>`, from)
		assert.Equal(t, from == model.ChecksFromPull, strings.Contains(html, "· on the PR"), from)
	}
}

func TestCard_SaysHowACommitGetsItsChecks(t *testing.T) {
	for want, c := range map[string]struct{ from, of string }{
		"A newer green commit will do too":       {"", ""},
		"on the last commit of its pull request": {model.ChecksFromPull, "head"},
		"it needs a run of the checks on itself": {model.ChecksFromPull, ""},
	} {
		commit := model.Commit{SHA: "b1", ChecksOf: c.of}
		r := &rig{p: &projectmodel.Project{ID: bson.NewObjectID()}, st: &release.State{
			Line:   &model.Line{Production: "0", Base: "0", Checks: []string{"build"}, ChecksFrom: c.from, Commits: []model.Commit{commit}},
			Answer: release.Answer{Checks: &release.Block{Reason: release.ReasonNotGreen, Commit: &commit, Detail: "build failed"}},
		}}
		_, html := r.do(t, http.MethodGet, "/projects/"+r.p.ID.Hex()+"/release", nil)
		assert.Contains(t, html, want)
	}
}
