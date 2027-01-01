package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Verify commands run in Docker by default and in Apple container when the
// runner is set to it; the flags differ only where the two CLIs differ.
func TestVerifier_ContainerArgsPerRuntime(t *testing.T) {
	p := &VerifyPlan{Folder: "/runs/HERO-1/repo", Image: "iamhero/verify-go:2"}

	d := &verifier{CacheDir: t.TempDir(), Runtime: SandboxDocker}
	require.Equal(t, "docker", d.box())
	args := strings.Join(d.containerArgs(p, "go test ./...", "iamhero-verify-x"), " ")
	require.Contains(t, args, "run --rm --name iamhero-verify-x --network none --hostname verify --add-host verify:127.0.0.1 --oom-score-adj 500 --init --cpus 8 -m 8G")
	require.NotContains(t, args, "--no-dns")
	require.NotContains(t, args, "--progress")
	require.True(t, strings.HasSuffix(args, "iamhero/verify-go:2 sh -c go test ./..."))

	a := &verifier{CacheDir: t.TempDir(), Runtime: SandboxApple}
	require.Equal(t, "container", a.box())
	args = strings.Join(a.containerArgs(p, "true", "iamhero-verify-x"), " ")
	require.NotContains(t, args, "--oom-score-adj", "each has a machine of its own")
	require.Contains(t, args, "--network none --progress none --no-dns --init -c 8 -m 8G")
}
