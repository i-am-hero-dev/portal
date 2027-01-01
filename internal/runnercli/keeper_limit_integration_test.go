//go:build night

package runnercli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// limitedAgent meets its usage limit at its first message.
var limitedAgent = strings.Replace(listeningAgent, `        *'please finish'*)`,
	`        *hello*) say '{"type":"result","subtype":"success","is_error":true,"result":"You'"'"'ve hit your session limit"}' ;;
        *'usage limit that stopped you'*) say '{"type":"result","subtype":"success","result":"finished"}' ;;
        *'please finish'*)`, 1)

func startLimited(t *testing.T) *sendEnv {
	t.Helper()
	return startLimitedAs(t, limitedAgent)
}

func startLimitedAs(t *testing.T, script string) *sendEnv {
	t.Helper()
	e := startSendEnv(t, script, false, func(e *sendEnv) { e.beat = testPoll })
	require.True(t, e.waitForHub(func() bool { return e.fresh().WaitsForLimit() }, 20*time.Second), e.log())
	return e
}

// The session stays, takes no place, survives a restart of the runner, and goes
// on after the reset with the same agent. Nobody is asked and no try is used.
func TestLimit_TheSessionGoesOnAfterTheReset(t *testing.T) {
	t.Parallel()
	e := startLimited(t)
	r := e.fresh()
	require.Equal(t, model.RunRunning, r.State)
	require.Greater(t, r.Limit.Until.Sub(utc.Now()), 10*time.Minute)
	require.Eventually(t, func() bool { return e.pool.active.Load() == 0 }, 5*time.Second, 20*time.Millisecond)

	e.stop()
	base := keeperBase(e.cfg.DataDir, e.run.ID.Hex())
	h, err := readLimit(base)
	require.NoError(t, err)
	require.True(t, h.waiting())
	h.Until = utc.Now().Add(2 * time.Second)
	writeLimit(t, base, h)
	e.pool = e.open()

	r = e.cleaned()
	require.Equal(t, model.RunCleaned, r.State)
	require.Zero(t, *r.ExitCode, r.Reason)
	require.NotNil(t, r.Limit.EndedAt)
	require.Equal(t, 1, strings.Count(e.log(), "START "), "one agent")
	require.Equal(t, 1, e.messages("usage limit that stopped you"))
}

func writeLimit(t *testing.T, base string, h *hostedLimit) {
	t.Helper()
	raw, err := json.Marshal(h)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(limitNote(base), raw, 0o600))
}

// The runner dies after the agent took the message and before it is written down that
// the wait is over. The next one finds that the agent has it.
func TestLimit_ARestartWhileTheMessageIsSent(t *testing.T) {
	t.Parallel()
	works := `say '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"on it"}]}}' ;;`
	e := startLimitedAs(t, strings.Replace(limitedAgent, `stopped you'*) say '{"type":"result","subtype":"success","result":"finished"}' ;;`, `stopped you'*) `+works, 1))
	base := keeperBase(e.cfg.DataDir, e.run.ID.Hex())
	e.stop()
	h, err := readLimit(base)
	require.NoError(t, err)
	h.Until = utc.Now()
	writeLimit(t, base, h)
	e.pool = e.open()
	require.True(t, e.waitForHub(func() bool { return e.fresh().Limit.EndedAt != nil }, 20*time.Second), e.log())
	require.Equal(t, 1, e.messages("usage limit that stopped you"))

	e.stop()
	h, err = readLimit(base)
	require.NoError(t, err)
	require.NotNil(t, h.GoOn)
	h.Until = utc.Now().Add(-time.Second) // as it was before the message
	writeLimit(t, base, h)
	e.pool = e.open()
	require.Eventually(t, func() bool {
		now, rerr := readLimit(base)
		return rerr == nil && !now.waiting()
	}, 20*time.Second, 20*time.Millisecond)
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	r := e.cleaned()
	require.Zero(t, *r.ExitCode, r.Reason)
	require.Equal(t, 1, e.messages("usage limit that stopped you"), e.log())
}

// The runner gave the wait up: the session ends with the reason, it does not hang.
func TestLimit_AGivenUpWaitEndsTheSession(t *testing.T) {
	t.Parallel()
	e := startLimited(t)
	base := keeperBase(e.cfg.DataDir, e.run.ID.Hex())
	e.stop()
	h, err := readLimit(base)
	require.NoError(t, err)
	h.Over = true
	writeLimit(t, base, h)
	e.pool = e.open()
	r := e.cleaned()
	require.NotZero(t, *r.ExitCode)
	require.Contains(t, r.Reason, "usage limit: ")
}

// The message names no reset, the program's own report of the login does.
func TestLimit_TheMeasuredReset(t *testing.T) {
	t.Parallel()
	reset := utc.Now().Add(72 * time.Hour).Truncate(time.Second)
	event := fmt.Sprintf(`hello*) say '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d}}'; say`, reset.Unix())
	e := startLimitedAs(t, strings.Replace(limitedAgent, `hello*) say`, event, 1))
	require.WithinDuration(t, reset, e.fresh().Limit.Until, time.Minute, "and three days are not too far away")
}

// A message of the owner during the wait ends it at once.
func TestLimit_AMessageOfTheOwnerEndsTheWait(t *testing.T) {
	t.Parallel()
	e := startLimited(t)
	require.NoError(t, e.cmds.SendOnWeb(e.person(), e.web("please finish")))
	r := e.cleaned()
	require.Zero(t, *r.ExitCode, r.Reason)
	require.Zero(t, e.messages("usage limit that stopped you"))
}

func TestLimit_AStopDuringTheWait(t *testing.T) {
	t.Parallel()
	e := startLimited(t)
	_, err := e.runs.StopHostedTask(t.Context(), e.rn.TenantID, e.fresh().TaskID)
	require.NoError(t, err)
	require.True(t, e.waitForHub(func() bool { return e.fresh().State == model.RunCleaned }, 30*time.Second))
	require.False(t, e.fresh().WaitsForLimit())
	require.True(t, e.fresh().CancelRequested)
}
