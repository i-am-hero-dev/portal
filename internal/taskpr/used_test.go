package taskpr_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/taskpr"
	"iamhero.dev/internal/taskpr/mocks"
	"iamhero.dev/pkg/tenant"
)

func TestUsed(t *testing.T) {
	const app, docs = "acme/app", "acme/docs"
	away := errors.New("away")
	for name, tc := range map[string]struct {
		has     bool
		hasErr  error
		repos   []string
		asked   map[string]bool
		askErr  error
		want    bool
		wantErr error
		// rules is what GitHub says of a repo that was never read, readErr why it does not.
		rules   map[string]bool
		readErr error
	}{
		"a task had one":                     {has: true, want: true},
		"nobody opened one yet, a repo asks": {repos: []string{docs, app}, asked: map[string]bool{docs: false, app: true}, want: true},
		"no repo asks":                       {repos: []string{docs, app}, asked: map[string]bool{docs: false, app: false}},
		"a repo never read asks": {
			repos: []string{docs, app}, asked: map[string]bool{docs: false}, rules: map[string]bool{app: true},
			want: true,
		},
		"a repo never read asks for none":       {repos: []string{app}, rules: map[string]bool{app: false}},
		"the App is not on it":                  {repos: []string{app}, readErr: taskpr.ErrNotConnected},
		"the App may not read it":               {repos: []string{app}, readErr: taskpr.ErrNoPermission, want: true},
		"its rules cannot be used":              {repos: []string{app}, readErr: prpolicy.ErrUnusable, want: true},
		"GitHub does not answer":                {repos: []string{app}, readErr: away, wantErr: away},
		"a project without a repo":              {},
		"the records cannot be read":            {hasErr: away, wantErr: away},
		"what the repos ask for cannot be read": {repos: []string{app}, askErr: away, wantErr: away},
	} {
		t.Run(name, func(t *testing.T) {
			project := bson.NewObjectID()
			projects, policies := mocks.NewProjects(t), mocks.NewPolicies(t)
			projects.EXPECT().HasPRs(mock.Anything, project).Return(tc.has, tc.hasErr).Once()
			policies.EXPECT().Asked(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, repo string) (bool, bool, error) {
				asks, known := tc.asked[repo]
				return asks, known, tc.askErr
			}).Maybe()
			github := mocks.NewGitHub(t)
			github.EXPECT().Rules(mock.Anything, "alice", mock.Anything).RunAndReturn(func(_ context.Context, _, repo string) (prpolicy.Policy, error) {
				asks, set := tc.rules[repo]
				assert.True(t, set || tc.readErr != nil, "GitHub is asked about %s, which was read", repo)
				return prpolicy.Policy{Required: asks}, tc.readErr
			}).Maybe()
			s := &taskpr.Service{GitHub: github, Projects: projects, Policies: policies, Repos: func(_ context.Context, id bson.ObjectID) ([]string, error) {
				assert.Equal(t, project, id)
				return tc.repos, nil
			}}
			got, err := s.Used(tenant.Set(t.Context(), "alice"), project)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, tc.want, got)
		})
	}
}
