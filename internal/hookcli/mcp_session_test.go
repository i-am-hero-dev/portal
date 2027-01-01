package hookcli

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
)

// The event names the session the way the plugin's MCP header does. The real
// script answers, for a process that is named "claude".
func TestBuildEventBody_SendsTheSessionOfItsMCPCalls(t *testing.T) {
	root, err := filepath.Abs("../../plugin/plugins/iamhero")
	require.NoError(t, err)
	if _, statErr := os.Stat(root); os.IsNotExist(statErr) {
		t.Skip("the plugin is not in this tree")
	}
	testfiles.Reads(t, filepath.Join(root, "scripts", "mcp-headers"))
	t.Setenv("CLAUDE_PLUGIN_ROOT", root)
	t.Setenv("IAMHERO_HOOK_TOKEN", "ihr_abc.def")

	claude := exec.Command("/bin/bash", "-c", `exec -a claude /bin/bash -c 'echo up; read -r _'`)
	in, err := claude.StdinPipe()
	require.NoError(t, err)
	out, err := claude.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, claude.Start())
	t.Cleanup(func() {
		_ = in.Close()
		_ = claude.Wait() // read ends with an error at end of input
	})
	_, err = bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)

	pid := strconv.Itoa(claude.Process.Pid)
	cfg := testCfg(t, "")
	send := func(parents ...string) any {
		t.Setenv(parentsEnv, strings.Join(parents, " "))
		// Not the bound of the hook: the test waits for the script, however busy the machine is.
		body := eventBodyWithin(context.Background(), cfg, []byte(`{"session_id":"s1","hook_event_name":"SessionStart"}`), time.Hour)
		require.NotNil(t, body)
		assert.NotContains(t, string(body), "ihr_abc", "the token the script prints is not in the event")
		var got struct {
			Ctx map[string]any `json:"_iamhero"`
		}
		require.NoError(t, json.Unmarshal(body, &got))
		return got.Ctx["mcp_session"]
	}
	assert.Regexp(t, `^[0-9]+-`+pid+`-[0-9]+$`, send(pid), "claude started the hook itself")
	assert.Regexp(t, `^[0-9]+-`+pid+`-[0-9]+$`, send("999999999", pid), "the shell between them has ended")
	assert.Empty(t, send("1"), "no claude above")
	assert.Empty(t, send())

	t.Setenv(parentsEnv, pid)
	body := eventBodyWithin(context.Background(), cfg, []byte(`{"session_id":"s1","hook_event_name":"SessionStart"}`), 0)
	assert.Contains(t, string(body), `"mcp_session":""`, "a script that is late: the event goes without the name")

	t.Setenv("CLAUDE_PLUGIN_ROOT", "")
	assert.Empty(t, send(pid), "a hook outside the plugin")
}

func TestParentPIDs(t *testing.T) {
	got := parentPIDs(time.Hour) // not the bound of the hook: ps may be slow here
	assert.Equal(t, strconv.Itoa(os.Getppid()), got[0])
	assert.Contains(t, childEnv(time.Hour), parentsEnv+"="+strings.Join(got, " "), "the detached child is told")

	assert.Equal(t, got[:1], parentPIDs(0), "ps is late: the parent alone")
}

// A claude that a tool of another session started has that session above it.
func TestWithShellParent(t *testing.T) {
	for ps, want := range map[string][]string{
		"  70 ttys001  /bin/sh\n":                {"80", "70"},
		"  70 ??       -zsh\n":                   {"80", "70"},
		"  70 ttys001  claude\n":                 {"80"},
		"  70 ttys001  /opt/homebrew/bin/node\n": {"80"},
		"":                                       {"80"},
	} {
		assert.Equal(t, want, withShellParent("80", ps), ps)
	}
}
