package runnercli

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// agentSilentAfter is how long the agent may print nothing before the
// runner's own log says so. A run that hangs (the sandbox stops answering,
// a command never returns) was invisible until the hour-long time limit;
// this line shows when the output stopped and what came last.
const agentSilentAfter = 5 * time.Minute

// localAgentLog keeps a copy of the agent's stream on the runner's disk,
// <dataDir>/logs/<TASK>-<run>.log, every line stamped with its time. The
// hub copy needs the hub to read it and has no times; this file is what a
// person on the runner opens when a run hangs or dies.
type localAgentLog struct {
	path string
	log  *zap.Logger
	mu   sync.Mutex
	last time.Time // time of the last line, for the silence watch
	tail string    // the last line, quoted in the silence warning
}

// newLocalAgentLog makes the logs folder; nil (no local copy) on failure.
func newLocalAgentLog(dataDir, taskKey, runID string, log *zap.Logger) *localAgentLog {
	dir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Warn("no local agent log", zap.Error(err))
		return nil
	}
	return &localAgentLog{path: filepath.Join(dir, taskKey+"-"+runID+".log"), log: log, last: utc.Now()}
}

// Write appends one piece of the stream. The file is opened per write so
// nothing has to close it when the run ends in any of its many ways.
func (l *localAgentLog) Write(text string) {
	if l == nil || text == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := utc.Now()
	l.last, l.tail = now, text
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		l.log.Debug("local agent log write", zap.Error(err))
		return
	}
	if _, err = f.WriteString(now.Format("15:04:05 ") + text); err != nil {
		l.log.Debug("local agent log write", zap.Error(err))
	}
	if err = f.Close(); err != nil {
		l.log.Debug("local agent log close", zap.Error(err))
	}
}

// watch warns in the runner log every agentSilentAfter of silence, until
// done is closed.
func (l *localAgentLog) watch(done <-chan struct{}, task string) {
	if l == nil {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	warned := time.Time{}
	for {
		select {
		case <-done:
			return
		case <-t.C:
			l.mu.Lock()
			last, tail := l.last, l.tail
			l.mu.Unlock()
			if utc.Now().Sub(last) >= agentSilentAfter && utc.Now().Sub(warned) >= agentSilentAfter {
				warned = utc.Now()
				l.log.Warn("agent silent", zap.String("task", task),
					zap.Duration("for", utc.Now().Sub(last).Round(time.Second)),
					zap.String("last", clip(tail, 200)), zap.String("log", l.path))
			}
		}
	}
}
