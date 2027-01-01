package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// LogNotifier pushes "a run of this task has new output" to open task pages.
type LogNotifier interface {
	RunLogChanged(tenantID, taskID string)
}

// Per-run limit on log posts: a runner sends one every ~2 s, so this is
// well above honest use and well below a loop gone wrong.
const (
	logRateLimit  = 30
	logRateWindow = 10 * time.Second
)

// RunLogs implements runner.RunLogService. The output does not
// go through Temporal: the workflow only watches deadlines, and a payload
// per chunk would fill its history.
type RunLogs struct {
	logs    runner.RunLogStorage
	runs    runner.RunStorage
	tasks   Tasks
	limiter runner.Limiter
	notify  LogNotifier // optional: live push
	log     *zap.Logger
	timeFn  func() time.Time
}

var _ runner.RunLogService = (*RunLogs)(nil)

// NewRunLogs creates the service; all dependencies but the notifier are required.
func NewRunLogs(logs runner.RunLogStorage, runs runner.RunStorage, tasks Tasks, limiter runner.Limiter, log *zap.Logger) *RunLogs {
	return &RunLogs{logs: logs, runs: runs, tasks: tasks, limiter: limiter, log: log, timeFn: utc.DefaultTimeFn()}
}

// SetNotifier enables the live push of new output.
func (s *RunLogs) SetNotifier(n LogNotifier) { s.notify = n }

// Append stores a chunk of the runner's own live run. The output is untrusted
// text: it is made valid UTF-8 and stripped of control characters here, and
// views escape it again.
func (s *RunLogs) Append(ctx context.Context, rn *model.Runner, runID string, chunk []byte, replace bool) error {
	if len(chunk) > proto.MaxLogChunk {
		return runner.ErrLogTooLarge
	}
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return runner.ErrRunNotFound
	}
	r, err := s.runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return err
	}
	// Exited is still live: the runner flushes its last lines before it
	// reports exited, and after cleaned the log is closed.
	if err = runner.CheckLease(ctx, r); err != nil {
		return err
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) {
		return runner.ErrRunNotFound
	}
	ok, err := s.limiter.Allow(ctx, "runlog:"+runID, logRateLimit, logRateWindow)
	if err != nil {
		return fmt.Errorf("run log rate limit: %w", err)
	}
	if !ok {
		return runner.ErrRateLimited
	}
	text := cleanLog(string(chunk))
	if text == "" && !replace {
		return nil
	}
	ctx, cancel, err := admitEffect(ctx, s.runs, r)
	if err != nil {
		return err
	}
	defer cancel()
	if err := s.logs.Append(ctx, rn.TenantID, id, r.TaskID, text, replace, s.timeFn()); err != nil {
		return err
	}
	if s.notify != nil {
		s.notify.RunLogChanged(rn.TenantID, r.TaskID.Hex())
	}
	return nil
}

// cleanLog makes a chunk safe to store and show: invalid UTF-8 becomes the
// replacement character (MongoDB refuses invalid strings), and every control
// character except newline and tab is dropped (NUL, escape sequences that
// would repaint a terminal, carriage returns that hide text). A bare ESC is
// removed, so what is left of an ANSI sequence is plain visible text.
func cleanLog(s string) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}

// Tail returns the task's newest run and its log. The task lookup applies
// the caller's area scope, so a token limited to other areas cannot read a
// log through a task it may not see.
func (s *RunLogs) Tail(ctx context.Context, taskID bson.ObjectID) (*model.Run, *model.RunLog, error) {
	if _, err := s.tasks.GetByID(ctx, taskID.Hex()); err != nil {
		return nil, nil, err
	}
	rs, err := s.runs.ListByTask(ctx, taskID, 1)
	if err != nil || len(rs) == 0 {
		return nil, nil, err
	}
	if run := rs[0].SeenBy(caller(ctx)); run.Others {
		return run, nil, nil // the output of a session is its owner's
	}
	l, err := s.logs.Get(ctx, rs[0].TenantID, rs[0].ID)
	if err != nil {
		if errors.Is(err, runner.ErrNoRunLog) {
			return rs[0], nil, nil
		}
		return nil, nil, err
	}
	return rs[0], l, nil
}
