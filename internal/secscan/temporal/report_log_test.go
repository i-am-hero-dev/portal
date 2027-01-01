package temporal

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/converter"
	sdklog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/logmask"
	"iamhero.dev/pkg/temporaltest"
)

// history keeps every value that goes into the history of a workflow or comes out of it.
type history struct {
	converter.DataConverter
	kept strings.Builder
}

func (h *history) ToPayloads(v ...any) (*commonpb.Payloads, error) {
	p, err := h.DataConverter.ToPayloads(v...)
	for _, one := range p.GetPayloads() {
		h.kept.Write(one.GetData())
	}
	return p, err
}

// logged makes a logger and an environment whose workflow writes to it.
func logged() (*zap.Logger, *strings.Builder, *testsuite.TestWorkflowEnvironment) {
	out := &strings.Builder{}
	log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewDevelopmentEncoderConfig()), zapcore.Lock(zapcore.AddSync(out)), zap.DebugLevel))
	suite := &testsuite.WorkflowTestSuite{}
	suite.SetLogger(sdkLogger{log.Sugar()})
	env := suite.NewTestWorkflowEnvironment()
	env.SetWorkerOptions(worker.Options{DeadlockDetectionTimeout: temporaltest.Limit})
	env.SetTestTimeout(temporaltest.Limit)
	return log, out, env
}

type sdkLogger struct{ *zap.SugaredLogger }

var _ sdklog.Logger = sdkLogger{}

func (l sdkLogger) Debug(msg string, kv ...any) { l.Debugw(msg, kv...) }
func (l sdkLogger) Info(msg string, kv ...any)  { l.Infow(msg, kv...) }
func (l sdkLogger) Warn(msg string, kv ...any)  { l.Warnw(msg, kv...) }
func (l sdkLogger) Error(msg string, kv ...any) { l.Errorw(msg, kv...) }

func TestReport_TheWALFailsOnEveryTry(t *testing.T) {
	r := newRig(t)
	r.step(r.on("a", "x"))
	r.store.EXPECT().Finish(alice, r.id, finished).RunAndReturn(accept).Once()
	r.store.EXPECT().Finish(alice, r.id, finished).Return(&model.Result{StartedAt: r.now, Repos: 2}, false, nil).Times(attempts - 1)
	log, out, env := logged()
	r.scans.Logger, r.log.zap = log, log
	r.logs(attempts)
	r.log.storage.EXPECT().Insert(alice, mock.Anything).Return(false, errNotDone).Times(attempts)
	require.Error(t, r.runIn(env))
	assert.Equal(t, attempts, r.log.calls)
	assert.Less(t, r.took, scanTime)
	var line string
	for l := range strings.SplitSeq(out.String(), "\n") {
		if strings.Contains(l, "was not stored or not reported") {
			line = l
		}
	}
	assert.Contains(t, line, `"ERROR"`)
	assert.Contains(t, line, r.id.Hex())
	assert.Equal(t, 1, r.told, "the result is stored, so the page shows it")

	r.step(r.on("a", "x"))
	r.reported()
	r.scan()
	assert.Len(t, r.entries(), 1, "the next scan reports itself")
}

func TestReport_NothingPrivate(t *testing.T) {
	r := newRig(t)
	token := logmask.ShapeSamples()[3]
	r.push(shop, "b", `key := "`+token+`"`)
	r.git.commits[sha("b")].Files[0].Path = "backup/" + token + ".go"
	// And a file that GitHub does not show in full, so that there is a problem to tell.
	r.git.commits[sha("b")].Files[0].Added = 2
	r.lists(shop, "a", "b", "b")
	r.stands(shop, "b", true, nil)

	log, out, env := logged()
	r.scans.Logger, r.log.zap = log, log
	r.step(r.on("a", "x"))
	r.takesFindings()
	r.reported()
	kept := &history{DataConverter: converter.GetDefaultDataConverter()}
	env.SetDataConverter(kept)
	require.NoError(t, r.runIn(env))

	all := r.entries()
	require.Len(t, all, 1)
	assert.Equal(t, "Security scan: not complete, findings: 1", all[0].Title)
	assert.Contains(t, all[0].Body, "commit bbbbbbbb has a change that is too large for GitHub to show")
	require.Contains(t, kept.kept.String(), sha("b"), "the history is looked at")
	require.NotEmpty(t, out.String(), "and so is the log")
	for where, text := range map[string]string{"entry": all[0].Title + all[0].Body, "history": kept.kept.String(), "log": out.String()} {
		for _, private := range []string{token, "backup/", "key :="} {
			assert.NotContains(t, text, private, where)
		}
	}
}
