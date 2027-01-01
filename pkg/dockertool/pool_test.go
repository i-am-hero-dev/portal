package dockertool

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// Go keeps a result under the variables that the test read. The folder of the
// shared servers is another one in each run, so it must not be among them.
func TestFromPool_IsNotPartOfTheResult(t *testing.T) {
	if os.Getenv("TEST_POOL_CHILD") == "1" {
		require.Equal(t, "mongodb://shared", FromPool("mongo", func(string, string) error { return nil }))
		return
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte("mongodb://shared\n"), 0o600))
	log := filepath.Join(t.TempDir(), "read.log")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.testlogfile="+log) //nolint:gosec // this test binary
	cmd.Env = append(os.Environ(), "TEST_POOL_CHILD=1", PoolEnv+"="+dir)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	read, err := os.ReadFile(log) //nolint:gosec // written above
	require.NoError(t, err)
	require.Contains(t, string(read), "getenv TEST_POOL_CHILD\n", "the log has what the test read")
	require.NotContains(t, string(read), "getenv "+PoolEnv+"\n")
	require.Contains(t, string(read), "getenv "+ServersEnv+"\n", "how the servers are started is a part of it")
	require.Contains(t, string(read), "getenv "+dockerEnv+"\n", "and so are the images")
}

// Two users of a server at once have different numbers, and a given back one is free.
func TestNumber_OneUserEach(t *testing.T) {
	t.Setenv(PoolEnv, t.TempDir())
	first, a, err := Number("redis", 2)
	require.NoError(t, err)
	second, b, err := Number("redis", 2)
	require.NoError(t, err)
	require.Equal(t, []int{1, 2}, []int{first, second})
	none, c, err := Number("redis", 2)
	require.NoError(t, err)
	require.Zero(t, none)
	require.Nil(t, c)
	require.NoError(t, a.Close())
	again, d, err := Number("redis", 2)
	require.NoError(t, err)
	require.Equal(t, 1, again)
	require.NoError(t, b.Close())
	require.NoError(t, d.Close())
}

// A server on its way is waited for, or each package that asks early starts one more. One
// that failed, or whose script was killed, holds nobody up.
func TestFromPool_WaitsForAServerOnItsWay(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(PoolEnv, dir)
	put := func(name, text string) string {
		name = filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(name, []byte(text), 0o600))
		return name
	}
	good := func(string, string) error { return nil }
	put("1.mongo.starting", "")
	got := make(chan string, 1)
	go func() { got <- FromPool("mongo", good) }()
	select {
	case uri := <-got:
		t.Fatalf("did not wait, got %q", uri)
	case <-time.After(500 * time.Millisecond):
	}
	put("1.mongo", "mongodb://late\n")
	require.Equal(t, "mongodb://late", <-got)

	put("1.failing.starting", "")
	put("1.failing.failed", "")
	begin := utc.Now()
	require.False(t, starting("failing"))
	require.Empty(t, FromPool("failing", good))
	require.Less(t, utc.Now().Sub(begin), 5*time.Second)
	before := utc.Now().Add(-startLimit - time.Second)
	require.NoError(t, os.Chtimes(put("1.redis.starting", ""), before, before))
	require.Empty(t, FromPool("redis", good))
	put("1.none", "")
	require.Empty(t, FromPool("none", func(uri, _ string) error {
		t.Errorf("asked a server without an address: %q", uri)
		return nil
	}))
}

func TestPackageIn(t *testing.T) {
	require.Equal(t, "internal/task/storage", packageIn("/src/iamhero/internal/task/storage", nil))
	require.Equal(t, "pkg/mg", packageIn("/src/iamhero/pkg/mg", nil))
	require.Equal(t, filepath.Base(os.Args[0]), packageIn("", os.ErrNotExist))
}

// A server that was good is asked again for each user: it may have ended. One slow answer
// is not the end of it, two are.
func TestFromPool_AsksAGoodServerAgain(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(PoolEnv, dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte("mongodb://shared host"), 0o600))
	var answer error
	asked, slow := 0, false
	use := func() string {
		return FromPool("mongo", func(uri, host string) error {
			require.Equal(t, "mongodb://shared host", uri+" "+host)
			asked++
			if slow {
				slow = false
				return errors.New("timeout")
			}
			return answer
		})
	}
	require.Equal(t, "mongodb://shared", use())
	require.Equal(t, "mongodb://shared", use())
	require.Equal(t, 2, asked)
	slow = true
	require.Equal(t, "mongodb://shared", use())
	require.Equal(t, 4, asked)
	answer = errors.New("connection refused")
	require.Empty(t, use())
	require.Empty(t, use())
	require.Equal(t, 6, asked)
}
