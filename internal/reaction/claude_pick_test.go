package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

type madeBy struct {
	authors Authors
	err     error
	asked   *Record
}

func (m *madeBy) Authors(_ context.Context, r *Record) (Authors, error) {
	m.asked = r
	return m.authors, m.err
}

// inRepo has the commit in one repo.
type inRepo struct{ repo string }

func (c inRepo) Find(_ context.Context, _, repo, sha string) (Commit, error) {
	if repo != c.repo {
		return Commit{}, ErrNoCommit
	}
	return Commit{SHA: sha, At: noon}, nil
}

func (inRepo) Contains(context.Context, string, string, string, string) (bool, error) {
	return false, nil
}

func TestClaudePick(t *testing.T) {
	const opus, sonnet, fable = "claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2"
	for name, tc := range map[string]struct {
		by   madeBy
		repo string
		want string
		err  string
	}{
		"Codex alone":               {by: madeBy{authors: Authors{Main: []string{"codex"}}}, want: sonnet},
		"Codex by its model":        {by: madeBy{authors: Authors{Main: []string{"gpt-6.2-sol"}}}, want: sonnet},
		"Codex and Opus":            {by: madeBy{authors: Authors{Main: []string{"codex", "claude-opus-5-5"}}}, want: sonnet},
		"Codex and an older Sonnet": {by: madeBy{authors: Authors{Main: []string{"codex", "claude-sonnet-5-0[1m]"}}}, want: fable},
		"Codex and Fable":           {by: madeBy{authors: Authors{Main: []string{"codex", fable}}}, want: sonnet},
		"a helper took part too":    {by: madeBy{authors: Authors{Main: []string{"codex", opus}, Helpers: []string{sonnet}}}, want: fable},
		"only Opus is free":         {by: madeBy{authors: Authors{Main: []string{"codex", sonnet, fable}}}, err: "Sonnet and Fable both"},
		"only Opus is free, one of the two was a helper": {by: madeBy{authors: Authors{Main: []string{"codex", sonnet}, Helpers: []string{fable}}}, err: "Sonnet and Fable both"},
		"all of them took part":                          {by: madeBy{authors: Authors{Main: []string{"codex", opus, sonnet}, Helpers: []string{fable}}}, err: "Sonnet and Fable both"},
		"nobody knows who":                               {by: madeBy{err: ErrAuthorUnknown}, err: "does not know which models"},
		"the commit is not there":                        {repo: "acme/other", err: "in no repo of the project"},
	} {
		t.Run(name, func(t *testing.T) {
			repo := "acme/shop"
			if tc.repo != "" {
				repo = tc.repo
			}
			p := &ClaudePick{
				Authors: &tc.by, Commits: inRepo{repo}, Now: func() time.Time { return noon.Add(time.Hour) },
				Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/site", "acme/shop"}, nil },
			}
			got, err := p.Pick(t.Context(), &taskmodel.Task{ID: bson.NewObjectID()}, "1a2b3c4d5e6f")
			assert.Equal(t, tc.want, got)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, noon, tc.by.asked.CommittedAt, "who made it is told by its time")
		})
	}
}

// A report review has no commit: the authors are those of the work up to its hand-over.
func TestClaudePick_AReport(t *testing.T) {
	by := &madeBy{authors: Authors{Main: []string{"codex"}}}
	p := &ClaudePick{Authors: by, Now: func() time.Time { return noon }}
	got, err := p.Pick(t.Context(), &taskmodel.Task{ID: bson.NewObjectID()}, "")
	require.NoError(t, err)
	assert.Equal(t, "claude-sonnet-5-6", got)
	assert.True(t, by.asked.OfReport)
}
