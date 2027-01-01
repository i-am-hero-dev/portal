package runnercli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// Without a token a private repo looks as if it were not there: the reason says so first.
func TestFindCommit_NoTokenIsNamed(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("a-long-folder/", 13)) + "/"
	noToken := errors.New("the hub gave no token")
	w := &Workspace{Cfg: &Config{DataDir: t.TempDir(), github: long}, Tokens: func(context.Context, string, string) (string, error) { return "", noToken }}
	_, _, err := w.findCommit(t.Context(), &proto.Run{ID: "r", ReviewCommit: strings.Repeat("a", 40), Repos: []string{"acme/some-long-name"}})
	require.ErrorIs(t, err, noToken)
	require.Contains(t, trimReason(notFilled(err).Error()), noToken.Error())

	mirror := filepath.Join(t.TempDir(), "mirror.git") // it was fetched while there was a token
	run(t, t.TempDir(), "init", "--quiet", "--bare", mirror)
	run(t, mirror, "remote", "add", "origin", long+"acme/some-long-name.git")
	err = w.haveCommit(t.Context(), "r", "acme/some-long-name", strings.Repeat("a", 40), mirror)
	require.ErrorIs(t, err, noToken)
	require.Contains(t, trimReason(notFilled(err).Error()), noToken.Error())
}
