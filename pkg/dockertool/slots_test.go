package dockertool

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// As many test binaries as there are slots go on at once, the next one waits
// for one of them to end, also when it is killed. The binary starts itself.
func TestTakeSlot(t *testing.T) {
	if dir := os.Getenv("DOCKERTOOL_SLOT_DIR"); dir != "" {
		require.NoError(t, takeSlot(dir, time.Minute))
		require.NoError(t, takeSlot(dir, time.Minute), "the second server of a binary has its turn already")
		require.NoError(t, os.WriteFile(os.Getenv("DOCKERTOOL_SLOT_TAKEN"), nil, 0o600)) //nolint:gosec // named by this test
		time.Sleep(time.Minute)
		return
	}
	dir, taken := t.TempDir(), t.TempDir()
	start := func(name string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTakeSlot$") //nolint:gosec // this test binary
		cmd.Env = append(os.Environ(), "DOCKERTOOL_SLOT_DIR="+dir, "DOCKERTOOL_SLOT_TAKEN="+taken+"/"+name)
		require.NoError(t, cmd.Start())
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return cmd
	}
	has := func(n int) func() bool {
		return func() bool {
			files, err := os.ReadDir(taken)
			return err == nil && len(files) == n
		}
	}
	var first *exec.Cmd
	for i := range MongoSlots {
		first = start(string(rune('a' + i)))
	}
	require.Eventually(t, has(MongoSlots), 20*time.Second, 50*time.Millisecond)
	start("next")
	require.Never(t, has(MongoSlots+1), time.Second, 100*time.Millisecond)
	require.NoError(t, first.Process.Kill())
	require.Eventually(t, has(MongoSlots+1), 20*time.Second, 50*time.Millisecond)

	slot.Lock()
	mine, gaveUp := slot.held, slot.gaveUp // of another test of this binary
	slot.held, slot.gaveUp = nil, false
	slot.Unlock()
	defer func() { slot.held, slot.gaveUp = mine, gaveUp }()
	begin := time.Now()
	require.NoError(t, takeSlot(dir, 300*time.Millisecond), "after the wait it goes on without a turn")
	require.Less(t, time.Since(begin), 5*time.Second)
	require.Nil(t, slot.held)
	begin = time.Now()
	require.NoError(t, takeSlot(dir, time.Minute), "its next server does not wait again")
	require.Less(t, time.Since(begin), 5*time.Second)
}
