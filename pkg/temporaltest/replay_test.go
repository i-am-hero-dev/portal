package temporaltest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// order is a workflow as it was when its history was recorded: it packs a
// parcel, waits for the driver and sends it.
func order(ctx workflow.Context, id string) error {
	if err := do(ctx, "sample.pack", id); err != nil {
		return err
	}
	workflow.GetSignalChannel(ctx, "driver").Receive(ctx, nil)
	return do(ctx, "sample.send", id)
}

func do(ctx workflow.Context, step, id string) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
	return workflow.ExecuteActivity(ctx, step, id).Get(ctx, nil)
}

// orderWeighed has a new step before the recorded ones.
func orderWeighed(ctx workflow.Context, id string) error {
	if err := do(ctx, "sample.weigh", id); err != nil {
		return err
	}
	return order(ctx, id)
}

// orderWeighedSafely has the same step behind a version.
func orderWeighedSafely(ctx workflow.Context, id string) error {
	if workflow.GetVersion(ctx, "weigh-first", workflow.DefaultVersion, 1) >= 1 {
		if err := do(ctx, "sample.weigh", id); err != nil {
			return err
		}
	}
	return order(ctx, id)
}

// orderThanked has a new step after the last recorded one.
func orderThanked(ctx workflow.Context, id string) error {
	if err := order(ctx, id); err != nil {
		return err
	}
	return do(ctx, "sample.thank", id)
}

// orderSentAtOnce lost a wait and a step.
func orderSentAtOnce(ctx workflow.Context, id string) error { return do(ctx, "sample.send", id) }

// orderRenamed has another name for a step.
func orderRenamed(ctx workflow.Context, id string) error {
	if err := do(ctx, "sample.wrap", id); err != nil {
		return err
	}
	workflow.GetSignalChannel(ctx, "driver").Receive(ctx, nil)
	return do(ctx, "sample.send", id)
}

// notice is a workflow of one step, most of ours are.
func notice(ctx workflow.Context) error { return do(ctx, "sample.tell", "") }

func noticeRenamed(ctx workflow.Context) error { return do(ctx, "sample.say", "") }

func noticeWeighed(ctx workflow.Context) error {
	if err := do(ctx, "sample.weigh", ""); err != nil {
		return err
	}
	return notice(ctx)
}

func noticeWeighedSafely(ctx workflow.Context) error {
	if workflow.GetVersion(ctx, "weigh-first", workflow.DefaultVersion, 1) >= 1 {
		return noticeWeighed(ctx)
	}
	return notice(ctx)
}

func noticeThanked(ctx workflow.Context) error {
	if err := notice(ctx); err != nil {
		return err
	}
	return do(ctx, "sample.thank", "")
}

const samples = "testdata/histories"

var sampleCases = []Case{
	{Workflow: "sample.order", Name: "sent", Input: `"parcel-1"`, Steps: []Step{{Signal: "driver"}}},
	{Workflow: "sample.order", Name: "waits-for-the-driver", Input: `"parcel-2"`},
	{Workflow: "sample.notice", Name: "told"},
}

func as(name string, w any) func(worker.Worker) {
	return func(r worker.Worker) { r.RegisterWorkflowWithOptions(w, workflow.RegisterOptions{Name: name}) }
}

func registerSamples(w worker.Worker) {
	as("sample.order", order)(w)
	as("sample.notice", notice)(w)
}

func TestReplay_OneStep(t *testing.T) {
	file := sampleCases[2].File(samples)
	for _, w := range []any{notice, noticeWeighedSafely, noticeThanked} {
		require.NoError(t, Replay(as("sample.notice", w), file))
	}
	for _, w := range []any{noticeRenamed, noticeWeighed} {
		require.ErrorIs(t, Replay(as("sample.notice", w), file), ErrStuck)
	}
}

// The replay takes two names with the same end for one; the check of the
// registered names tells them apart.
func TestOrphans(t *testing.T) {
	file := sampleCases[2].File(samples)
	telling := func(name string) func(worker.Worker) {
		return func(w worker.Worker) {
			as("sample.notice", func(ctx workflow.Context) error { return do(ctx, name, "") })(w)
			w.RegisterActivityWithOptions(func() error { return nil }, activity.RegisterOptions{Name: name})
		}
	}
	require.NoError(t, Replay(telling("other.tell"), file), "the SDK does not see the difference")
	orphans, err := Orphans(telling("other.tell"), file)
	require.NoError(t, err)
	require.Equal(t, []string{"sample.tell"}, orphans)
	orphans, err = Orphans(telling("sample.tell"), file)
	require.NoError(t, err)
	require.Empty(t, orphans)
}

// Another name for the last step is seen in a finished history as well.
func TestReplay_LastStepRenamed(t *testing.T) {
	file := sampleCases[0].File(samples)
	renamed := func(ctx workflow.Context, id string) error {
		if err := do(ctx, "sample.pack", id); err != nil {
			return err
		}
		workflow.GetSignalChannel(ctx, "driver").Receive(ctx, nil)
		return do(ctx, "sample.post", id)
	}
	require.ErrorIs(t, Replay(as("sample.order", renamed), file), ErrStuck)
	for _, c := range sampleCases {
		unnoticed, err := Unnoticed(registerSamples, c.File(samples))
		require.NoError(t, err)
		require.Empty(t, unnoticed)
	}
}

func TestReplay_AddedStep(t *testing.T) {
	for _, c := range sampleCases[:2] {
		file := c.File(samples)
		t.Run(c.Name, func(t *testing.T) {
			require.NoError(t, Replay(as("sample.order", order), file), "the code that made the history")

			err := Replay(as("sample.order", orderWeighed), file)
			require.ErrorIs(t, err, ErrStuck)
			require.ErrorContains(t, err, `workflow "sample.order"`)
			require.ErrorContains(t, err, file)
			require.ErrorContains(t, err, "workflow.GetVersion", "it says what to do")

			require.NoError(t, Replay(as("sample.order", orderWeighedSafely), file), "the same step behind a version")
		})
	}
}

func TestReplay_OtherChanges(t *testing.T) {
	sent, waits := sampleCases[0].File(samples), sampleCases[1].File(samples)
	for _, file := range []string{sent, waits} {
		require.NoError(t, Replay(as("sample.order", orderThanked), file), "a step after the last one is new for every running workflow")
		require.ErrorIs(t, Replay(as("sample.order", orderSentAtOnce), file), ErrStuck)
		require.ErrorIs(t, Replay(as("sample.order", orderRenamed), file), ErrStuck)
		require.ErrorIs(t, Replay(as("sample.parcel", order), file), ErrStuck, "nobody runs the old name any more")
	}
}

// A history saved from a server holds the names and the data of real people.
func TestLoad_RefusesAForeignHistory(t *testing.T) {
	own, err := os.ReadFile(sampleCases[0].File(samples))
	require.NoError(t, err)
	for name, text := range map[string]string{
		"from a worker": strings.Replace(string(own), `"identity": "history-recorder"`, `"identity": "42@laptop"`, 1),
		"no identity":   `{"events":[]}`,
	} {
		file := filepath.Join(t.TempDir(), "h.json")
		require.NoError(t, os.WriteFile(file, []byte(text), 0o600))
		_, err = Load(file)
		require.ErrorIs(t, err, errForeign, name)
	}
}

// Makes the histories above when they are missing: make record-histories.
func TestRecordHistories(t *testing.T) {
	RecordMissing(t, samples, registerSamples, sampleCases)
}
