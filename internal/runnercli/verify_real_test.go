//go:build night

package runnercli

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestVerifier_RealContainer runs a plan for real in Apple container on the
// repo folder named by IAMHERO_VERIFY_REPO (a clone; generate may commit to
// it). Manual: it needs the verify image and minutes of build time.
//
//	IAMHERO_VERIFY_REPO=/path/to/clone go test -tags=night ./internal/runnercli -run RealContainer -v
func TestVerifier_RealContainer(t *testing.T) {
	repo := os.Getenv("IAMHERO_VERIFY_REPO")
	if repo == "" {
		t.Skip("IAMHERO_VERIFY_REPO not set")
	}
	rc, err := snapshotRecipe(context.Background(), repo, t.TempDir())
	require.NoError(t, err)
	p, err := planVerify(rc, repo, builtinSet())
	require.NoError(t, err)
	require.NotNil(t, p)
	var log strings.Builder
	v := &verifier{CacheDir: t.TempDir(), ModCache: goModCache(context.Background()), Out: func(s string) { log.WriteString(s) }}
	res, err := v.run(context.Background(), p)
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.HasPrefix(line, "$ ") || strings.HasPrefix(line, "[exit") || strings.Contains(line, "FAIL") || strings.Contains(line, "panic") || strings.HasPrefix(line, "──") {
			t.Log(line)
		}
	}
	require.NoError(t, err)
	t.Logf("pass=%v errors=%d", res.Pass, res.Errors)
}
