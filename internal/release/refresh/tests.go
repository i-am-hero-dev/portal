package refresh

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// Tests starts the tests of the newest commit that waits only for them. On a busy
// branch each push throws the waiting run of the commit before it out of the queue
// of GitHub, so a reviewed commit might never get its own. The commit is judged
// again from fresh facts when the run ends: its checks cause a read.
type Tests struct {
	Workflows  map[string]string // owner/name, lower-case → the file of the workflow
	Candidates Candidates
	Steps      release.Steps
	GitHub     release.Tester
}

// testsSettle is how long GitHub may take to list a run that was just started.
const testsSettle = 2 * time.Minute

// testsLooked is for how long a start that is not confirmed is looked for.
const testsLooked = 24 * time.Hour

// How a start of the tests is kept.
const (
	testsStarted    = "started"
	testsUnsure     = model.NotConfirmed // the answer of GitHub was lost
	testsNoAnswer   = "no_answer"        // lost again, and there is no run
	testsNotStarted = "not_started"      // GitHub refused it
)

// start starts the tests of a commit of the project that lacks them, once per
// commit, and keeps that as a step of it. A failure is a failed step, which the
// orchestrator is told of, and a later read tries again. A lost answer is no
// failure yet: the next read looks whether the run is there. started: a run may
// have begun now.
func (t *Tests) start(ctx context.Context, l *model.Line, log *zap.Logger) (started bool, err error) {
	if t == nil || t.Workflows[l.Repo] == "" {
		return false, nil
	}
	last, err := t.Steps.Last(ctx, l.ProjectID, model.StepTests)
	if err != nil {
		return false, err
	}
	// Whatever became of its commit: the tests may have ended by now.
	if err = t.confirm(ctx, l, last, log); err != nil {
		return false, err
	}
	st, err := t.Candidates.Candidate(ctx, l.ProjectID)
	if err != nil {
		return false, err
	}
	c := release.Untested(st)
	if c == nil || st.Line.Repo != l.Repo {
		return false, nil
	}
	own, err := t.of(ctx, l, c.SHA)
	if err != nil {
		return false, err
	}
	now := utc.Now()
	if last != nil && now.Sub(last.At) < testsSettle || own.Conclusion == testsStarted {
		return false, nil
	}
	runs, err := t.GitHub.TestRuns(ctx, l.TenantID, l.ProjectID, l.Repo, t.Workflows[l.Repo], c.SHA)
	if err != nil {
		return false, err
	}
	may := release.MayStartTests(runs, c.SHA)
	if release.OnlyPart(st, c) {
		may = release.MayStartAllTests(runs, c.SHA, c.ChecksAt)
	}
	if !may {
		return false, nil
	}
	err = t.GitHub.StartTests(ctx, l.TenantID, l.ProjectID, l.Repo, t.Workflows[l.Repo], c.SHA)
	s := &model.Step{ProjectID: l.ProjectID, SHA: c.SHA, Name: model.StepTests, Conclusion: testsStarted, Keys: c.Keys, At: now, SeenAt: now}
	if err == nil {
		logctx.L(ctx, log).Info("tests of a reviewed commit started", zap.String("commit", c.SHA))
		return true, t.begun(ctx, l, s, log)
	}
	logctx.L(ctx, log).Warn("tests of a reviewed commit not started", zap.String("commit", c.SHA), zap.Error(err))
	s.SeenAt = utc.Now() // the call can take longer than the orchestrator waits for a step to be stored
	unsure := errors.Is(err, release.ErrTestsUnsure)
	s.Conclusion = missed(own.Conclusion, unsure)
	s.Failed = s.Conclusion != testsUnsure
	if own.Failed || own.Before {
		over, serr := t.mended(ctx, st.Line, own)
		if serr != nil {
			return unsure, serr
		}
		if !over {
			s.SeenAt, s.Before = own.SeenAt, !s.Failed // it is told once
		}
	}
	return unsure, t.save(ctx, s)
}

// of is the last start at a commit, an empty step when there was none. Another
// commit may have been tried since.
func (t *Tests) of(ctx context.Context, l *model.Line, sha string) (*model.Step, error) {
	steps, err := t.Steps.Of(ctx, l.ProjectID, sha)
	if err != nil {
		return nil, err
	}
	for i := range steps {
		if steps[i].Name == model.StepTests {
			return &steps[i], nil
		}
	}
	return &model.Step{}, nil
}

// mended reports whether the tests of a later commit started after the last
// attempt at this one. The orchestrator takes that failure as mended then, told
// or not, so the next one is new.
func (t *Tests) mended(ctx context.Context, l *model.Line, own *model.Step) (bool, error) {
	at := slices.Index(l.Heads, own.SHA)
	if at < 0 {
		return false, nil
	}
	steps, err := t.Steps.Since(ctx, l.ProjectID, model.StepTests, own.At)
	return slices.ContainsFunc(steps, func(s model.Step) bool {
		return s.Conclusion == testsStarted && slices.Contains(l.Heads[at+1:], s.SHA)
	}), err
}

// missed is how a start without a yes of GitHub is kept. before is how the
// attempt before it at the same commit ended, "" when there was none: only a
// lost answer after a lost answer is a failure, one after a refusal is the first.
func missed(before string, unsure bool) string {
	switch {
	case !unsure:
		return testsNotStarted
	case before == testsUnsure || before == testsNoAnswer:
		return testsNoAnswer
	default:
		return testsUnsure
	}
}

// confirm corrects the last start, last included, when GitHub has its run though
// it did not say so.
func (t *Tests) confirm(ctx context.Context, l *model.Line, last *model.Step, log *zap.Logger) error {
	if last == nil || last.Conclusion == testsStarted || utc.Now().Sub(last.At) > testsLooked {
		return nil
	}
	runs, err := t.GitHub.TestRuns(ctx, l.TenantID, l.ProjectID, l.Repo, t.Workflows[l.Repo], last.SHA)
	if err != nil || !release.TestsBegan(runs, last.SHA) {
		return err
	}
	last.Failed, last.Before = false, false
	last.Conclusion, last.At = testsStarted, last.At.Add(time.Millisecond) // only a later step replaces one
	return t.begun(ctx, l, last, log)
}

// begun keeps a start that GitHub took and removes the tags of all earlier ones.
// One that cannot be removed now is tried again after the next start.
func (t *Tests) begun(ctx context.Context, l *model.Line, s *model.Step, log *zap.Logger) error {
	if err := t.save(ctx, s); err != nil {
		return err
	}
	steps, err := t.Steps.Since(ctx, l.ProjectID, model.StepTests, time.Time{})
	if err != nil {
		return err
	}
	for i := range steps {
		old := &steps[i]
		if old.SHA == s.SHA || old.TagGone {
			continue
		}
		if err = t.GitHub.RemoveTestsTag(ctx, l.TenantID, l.ProjectID, l.Repo, old.SHA); err != nil {
			logctx.L(ctx, log).Warn("tag of earlier tests not removed", zap.String("commit", old.SHA), zap.Error(err))
			continue
		}
		old.TagGone, old.At = true, old.At.Add(time.Millisecond)
		if err = t.save(ctx, old); err != nil {
			return err
		}
	}
	return nil
}

// save stores a step also when the waiter stops. If it is not stored, GitHub
// lists the run.
func (t *Tests) save(ctx context.Context, s *model.Step) error {
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTime)
	defer cancel()
	return t.Steps.Save(end, s)
}

// startTests does not hold up the read, which is stored by now.
func (a *Activity) startTests(ctx context.Context, l *model.Line) bool {
	log := a.Log.With(zap.String("repo", l.Repo), zap.String("project_id", l.ProjectID.Hex()))
	started, err := a.Tests.start(ctx, l, log)
	if err != nil {
		logctx.L(ctx, log).Warn("release: tests not looked at", zap.Error(err))
	}
	return started
}
