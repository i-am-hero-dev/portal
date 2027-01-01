package handlers_test

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// cardPage is the card that the browser tests show: their hub reads no GitHub, so
// it has no commits of its own.
const cardPage = "../../../tests/playwright/tests/fixtures/release-card.html"

// The browser test opens the card as it is now. After a change of the card run
// this test with WRITE_FIXTURES=1.
func TestCard_ForTheBrowserTests(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	commit := func(sha, parent string) model.Commit {
		return model.Commit{SHA: strings.Repeat(sha, 40), Title: "feat: step " + sha, At: at, Parents: []string{strings.Repeat(parent, 40)}, OnBranch: true}
	}
	live := strings.Repeat("0", 40)
	r := &rig{p: &projectmodel.Project{ID: bson.NewObjectID()}, st: &release.State{Line: &model.Line{
		Repo: "acme/app", Production: live, ProductionAt: at, Base: live, Branch: "main", Checks: []string{"build"}, ChecksFrom: model.ChecksFromPull, ReadAt: at,
		Commits: []model.Commit{commit("a", "0"), commit("b", "a"), commit("c", "b")}, Total: 3,
	}}}
	code, html := r.do(t, http.MethodGet, "/projects/"+r.p.ID.Hex()+"/release", nil)
	require.Equal(t, http.StatusOK, code)
	html = strings.ReplaceAll(html, r.p.ID.Hex(), "PROJECT") + "\n"
	if os.Getenv("WRITE_FIXTURES") != "" {
		require.NoError(t, os.WriteFile(cardPage, []byte(html), 0o600))
	}
	want, err := os.ReadFile(cardPage)
	require.NoError(t, err)
	require.Equal(t, string(want), html, "the card has changed: run this test with WRITE_FIXTURES=1")
}
