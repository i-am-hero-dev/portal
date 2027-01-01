package automerge_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/automerge/mocks/stores"
	taskmodel "iamhero.dev/internal/task/model"
)

// okOf answers Qualifies for the one commit that has an ok.
type okOf string

func (o okOf) Qualifies(_ context.Context, _ *taskmodel.Task, _, sha string, codexOnly bool) (bool, error) {
	return sha == string(o) && !codexOnly, nil // the ok is of no Codex
}

func TestMergeNote(t *testing.T) {
	down := errors.New("GitHub is down")
	for name, c := range map[string]struct {
		first string
		err   error
		ok    okOf
		agent bool
		noted bool
	}{
		"a merge into an approved commit": {first: "f1", ok: "f1", noted: true},
		"a merge into another commit":     {first: "f1", ok: "f0"},
		"no merge of main":                {ok: "f1"},
		"agent text, the ok of no Codex":  {first: "f1", ok: "f1", agent: true},
		"GitHub does not answer":          {err: down, ok: "f1"},
	} {
		t.Run(name, func(t *testing.T) {
			merges := stores.NewMerges(t)
			merges.EXPECT().MergedFrom(mock.Anything, "alice", "acme/shop", "h1").Return(c.first, c.agent, c.err).Once()

			note, err := (&automerge.MergeNote{Merges: merges, OK: c.ok}).Of(t.Context(), &taskmodel.Task{TenantID: "alice"}, "acme/shop", "h1")

			assert.ErrorIs(t, err, c.err)
			if c.noted {
				assert.Contains(t, note, "git show --remerge-diff h1")
				assert.Contains(t, note, "f1 has an ok")
				// For a sandbox that stops the write of the first command.
				assert.Contains(t, note, "git diff h1^2 h1")
				return
			}
			assert.Empty(t, note)
		})
	}
}
