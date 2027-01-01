package runnercli

import (
	"context"
	"errors"
	"os"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// errStartFailed means the start failure was already reported to the hub.
var errStartFailed = errors.New("start failed")

// startOther runs a hands-on or test run to its end and returns the exit
// code (the auto run is autoRun). An error means it never ran
// or the hub ended it while it started; both are already handled.
func (l *Loop) startOther(ctx context.Context, r *proto.Run, ws *Workspace, folders Folders, ship *LogShipper, shown *reported,
	stopPrep func(), report func(string, *int) (*proto.ReportReply, error), fail func(string), log *zap.Logger,
) (int, error) {
	var done <-chan error
	var stop func()
	var err error
	beat := func() string { return model.RunRunning }
	var kick <-chan struct{} // a hands-on run reports a waiting flip at once
	session := ""
	if r.Mode == model.ModeHandsOn {
		session = r.ResumeSession
		if session == "" {
			session = newUUID()
		}
		shown.setSession(session)
		folder := folders.Main()
		// The login the session starts on: refused with the reason when its
		// folder is gone, never replaced by another one.
		login, lerr := l.Cfg.LoginDir(os.Getenv, homeDir(), r.Profile)
		err = lerr
		switch {
		case err != nil: // refused below
		case r.TakeOver && len(folders.Repos) == 0:
			var release func() error
			if folder, release, err = ws.openHandoff(r.ID, session, login); err == nil {
				shown.setFolder(folder)
				defer func() {
					if rerr := release(); rerr != nil {
						log.Warn("release the taken over session", zap.Error(rerr))
					}
				}()
			}
		case r.TakeOver:
			folder, err = ws.takeOverFolder(ctx, folders, session, login, r.HostedCopy)
			if r.HostedCopy {
				shown.setFolder(folder)
			}
		case r.InFolder():
			// Only opened: the run's own (empty) folder is what is cleaned up.
			if folder, err = savedFolder(r.Start.Folder, l.Cfg.DataDir); err == nil {
				shown.setFolder(folder)
			}
		}
		if err == nil {
			h := &HandsOn{Herdr: l.herdr(), Run: r, Folder: folder, SessionID: session, Poll: l.HerdrPoll, Untrusted: handsOnUntrusted(r), Ship: ship, LoginDir: login, Note: ws.behindNote(ctx, folders.Repos)}
			h.Judge, h.Hub = l.judgeFor(login)
			done, stop, err = h.Start(ctx)
			kick = h.Changed()
			beat = func() string {
				if h.Waiting() {
					return model.RunWaiting // herdr sees a question or approval
				}
				return model.RunRunning
			}
		}
	} else {
		done, stop, err = l.startTest(folders.Main())
	}
	if err != nil {
		log.Error("start the work", zap.Error(err))
		fail("could not start: " + err.Error())
		return 0, errStartFailed
	}
	stopPrep()
	if _, err := report(model.RunRunning, nil); err != nil {
		if runEnded(err) || ctx.Err() != nil {
			// The hub ended the run while it was starting: do not work on
			// with a dead token.
			log.Warn("run ended while it started", zap.Error(err))
			stop()
			<-done
			return 0, errStartFailed
		}
		log.Warn("report running", zap.Error(err))
	}
	log.Info("run started", zap.String("folder", folders.Main()), zap.String("session", session))
	return l.watch(ctx, done, stop, beat, kick, report, log), nil
}

// reportExit tells the hub the run ended; a red verify goes
// with its reason so the run line says why there is no hand-over.
func (l *Loop) reportExit(ctx context.Context, runID string, report func(string, *int) (*proto.ReportReply, error), exit int, verifyWhy, step string, steps []model.RunStep, log *zap.Logger) {
	var err error
	if verifyWhy == "" {
		_, err = report(model.RunExited, &exit)
	} else {
		_, err = l.Hub.Report(ctx, runID, &proto.Report{State: model.RunExited, ExitCode: &exit, Error: trimReason(verifyWhy), Step: step, Steps: steps})
	}
	if err != nil {
		log.Warn("report exited", zap.Error(err))
	}
}

// workApart does a run that has no pipeline graph and shares nothing with the task's own.
func (l *Loop) workApart(ctx context.Context, r *proto.Run) bool {
	switch {
	case r.Review != nil:
		l.workReview(ctx, r)
	case r.QA != nil:
		l.workQA(ctx, r)
	default:
		return false
	}
	return true
}
