package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	automergemocks "iamhero.dev/internal/automerge/mocks"
	"iamhero.dev/internal/delivery"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskpr"
	taskprmocks "iamhero.dev/internal/taskpr/mocks"
	"iamhero.dev/pkg/tenant"
)

// policies keeps in known what each repo asked for when it was read.
func policies(t *testing.T, known map[string]bool) *taskprmocks.Policies {
	p := taskprmocks.NewPolicies(t)
	p.EXPECT().Asked(mock.Anything, "acme/portal").RunAndReturn(func(_ context.Context, repo string) (bool, bool, error) {
		asks, found := known[repo]
		return asks, found, nil
	}).Maybe()
	p.EXPECT().Keep(mock.Anything, "acme/portal", mock.Anything).RunAndReturn(func(_ context.Context, repo string, asks bool) error {
		known[repo] = asks
		return nil
	}).Maybe()
	return p
}

// noRecord is a delivery storage with nothing on record of the task.
func noRecord(t *testing.T) *deliverymocks.Storage {
	records := deliverymocks.NewStorage(t)
	records.EXPECT().Find(mock.Anything, bson.ObjectID{}).Return(nil, delivery.ErrNotFound).Maybe()
	return records
}

// runPR are the runs of a task that recorded a pull request of repo, none when "".
func runPR(t *testing.T, repo string) *automergemocks.Runs {
	var prs []automerge.RunPR
	if repo != "" {
		prs = []automerge.RunPR{{Repo: repo, Number: 7}}
	}
	runs := automergemocks.NewRuns(t)
	runs.EXPECT().PRs(mock.Anything, bson.ObjectID{}).Return(prs, nil).Maybe()
	return runs
}

// A repo that the App can no longer read is not one that asks for no pull request.
func TestTaskPRs_AHandOverAfterTheAccessIsLost(t *testing.T) {
	t.Parallel()
	const repo, sha = "acme/portal", "1111111111111111111111111111111111111111"
	for name, tc := range map[string]struct {
		installed, token int // what GitHub answers
		owner            string
		asked            bool
		err              string
		pr               string // the repo of a pull request of the task, of a repo that was never read
	}{
		"no contents permission":            {200, http.StatusUnprocessableEntity, "alice", false, "may not read its files", ""},
		"no contents permission, it asked":  {200, http.StatusForbidden, "alice", true, "may not read its files", ""},
		"the App was removed":               {404, 0, "alice", true, "no longer connected", ""},
		"the App is another account's now":  {200, 201, "bob", true, "no longer connected", ""},
		"the App was never there":           {404, 0, "alice", false, "", ""},
		"never this account's":              {200, 201, "bob", false, "", ""},
		"it is read, and has no rules file": {200, 201, "alice", true, "", ""},
		"never read, with a pull request":   {404, 0, "alice", false, "the task has a pull request there", "Acme/Portal"},
		"never read, with one elsewhere":    {404, 0, "alice", false, "", "acme/other"},
		"GitHub is down":                    {502, 0, "alice", false, "report again in a minute", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				say := func(status int, body map[string]any) {
					w.WriteHeader(status)
					assert.NoError(t, json.NewEncoder(w).Encode(body))
				}
				switch r.URL.Path {
				case "/repos/acme/portal/installation":
					say(tc.installed, map[string]any{"id": 42})
				case "/app/installations/42/access_tokens":
					say(tc.token, map[string]any{"token": "ghs_x", "expires_at": "2099-01-01T00:00:00Z"})
				case "/repos/acme/portal":
					say(200, map[string]any{"default_branch": "main"})
				case "/repos/acme/portal/git/ref/heads/main":
					say(200, map[string]any{"object": map[string]any{"sha": sha}})
				case "/repos/acme/portal/contents/" + prpolicy.Path:
					say(404, map[string]any{"message": "Not Found"})
				default:
					t.Errorf("unexpected %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			b64, _ := testKey(t)
			app, err := NewAppClient("123", b64, bound(t, bindings{42: {tc.owner}}))
			require.NoError(t, err)
			app.APIURL = srv.URL
			known := map[string]bool{repo: tc.asked}
			if tc.pr != "" {
				delete(known, repo)
			}
			s := &taskpr.Service{GitHub: TaskPRs{App: app}, Policies: policies(t, known), Records: noRecord(t), Runs: runPR(t, tc.pr), Log: zap.NewNop(),
				Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{repo}, nil }}
			for _, report := range []*taskmodel.Report{{NoCode: true}, {Commits: []taskmodel.CommitRef{{SHA: sha}}}} {
				err = s.CheckHandOver(tenant.Set(t.Context(), "alice"), &taskmodel.Task{Key: "DEMO-1"}, report)
				if tc.err != "" {
					require.ErrorContains(t, err, tc.err)
					require.ErrorContains(t, err, "Nothing is saved")
					assert.Equal(t, tc.asked, known[repo], "a failed read changes nothing")
					continue
				}
				require.NoError(t, err)
				assert.False(t, known[repo])
			}
		})
	}
}
