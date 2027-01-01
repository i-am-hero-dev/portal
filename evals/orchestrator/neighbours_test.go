//go:build orchestratoreval || realmodel

package orchestrator_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	agentmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	svcmocks "iamhero.dev/internal/task/service/mocks"
	walapi "iamhero.dev/internal/wal"
	walmocks "iamhero.dev/internal/wal/mocks"
	walmodel "iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// commitA1 is the one commit of the project after production.
var commitA1 = "a1b2c3d4" + strings.Repeat("0", 32)

// runs starts the runs of an orchestrator and no others. No task has one.
type runs struct {
	*mocks.Runs
	*mocks.ExecutorStarter
	*mocks.RunStarter
	*mocks.LimitWaits
}

func newRuns(t *testing.T) runs {
	m := runs{mocks.NewRuns(t), mocks.NewExecutorStarter(t), mocks.NewRunStarter(t), mocks.NewLimitWaits(t)}
	m.Runs.EXPECT().LatestRun(a, a).Return(nil, nil).Maybe()
	m.LimitWaits.EXPECT().LimitWaits(a).Return(nil, nil).Maybe()
	m.ExecutorStarter.EXPECT().StartExecutor(a, a, a).RunAndReturn(func(ctx context.Context, t *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
		if err := may(ctx); err != nil {
			return nil, err
		}
		return &mcpserver.RunView{State: "run of " + t.Key}, nil
	}).Maybe()
	otherwise[mcpserver.RunStarter](&m.RunStarter.Mock)
	return m
}

// sessionList has the open sessions of the scene, all in the project Work.
func (s *scene) sessionList(t *testing.T) *agentmocks.SessionList {
	m, seen := agentmocks.NewSessionList(t), utc.Now()
	var rows []eventmodel.SessionRow
	for _, o := range s.open {
		row := eventmodel.SessionRow{
			Session:  eventmodel.Session{SessionID: o.ID, Name: o.Name, ChannelSeenAt: &seen, LastEventAt: seen, MCPCallers: []string{actorOf(o.ID)}},
			Projects: []eventmodel.ProjectRef{{ID: s.project}}, ProjectsKnown: true,
		}
		for _, k := range s.tasks { // a session is bound to the task that it claimed
			if c := k.now().Claim; c != nil && c.ActorID == actorOf(o.ID) {
				row.TaskID, row.TaskKey = &k.id, k.key
			}
		}
		rows = append(rows, row)
		m.EXPECT().GetSession(a, o.ID).Return(&row, nil).Maybe()
	}
	m.EXPECT().ListSessions(a).Return(rows, nil).Maybe()
	m.EXPECT().GetSession(a, a).Return(nil, agentevent.ErrSessionNotFound).Maybe()
	otherwise[agentevent.SessionList](&m.Mock)
	return m
}

// messenger keeps what was sent in f.told.
func (f *fixture) messenger(t *testing.T) *mocks.SessionMessenger {
	m := mocks.NewSessionMessenger(t)
	m.EXPECT().SendAs(a, a, a, a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID, sid, from, text string) (*agentmsg.Message, error) {
		if from != "" { // the service does not know a run's session either
			return nil, errx.NotFound("from_session_id: unknown")
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.told = append(f.told, sid+": "+text)
		return &agentmsg.Message{ID: id, SessionID: sid}, nil
	}).Maybe()
	m.EXPECT().Recall(a, a).Return(false, nil).Maybe()
	otherwise[mcpserver.SessionMessenger](&m.Mock)
	return m
}

// releases: one commit that names no task waits after production.
func releases(t *testing.T) *mocks.Releases {
	m, base := mocks.NewReleases(t), strings.Repeat("0", 40)
	line := &releasemodel.Line{Repo: "acme/app", Production: base, Base: base, Branch: "main", Head: commitA1, Total: 1, Commits: []releasemodel.Commit{{SHA: commitA1, Title: "chore: x"}}}
	m.EXPECT().Candidate(a, a).Return(&release.State{Line: line, Answer: release.Answer{Blocked: &release.Block{
		Reason: release.ReasonNoTask, Commit: &line.Commits[0], Detail: "the commit names no task of the project, and its files are not read yet: that is tried at the next read, within the hour",
	}}}, nil).Maybe()
	m.EXPECT().Status(a, a, "").Return(&release.CommitStatus{SHA: base, Production: base, Where: releasemodel.WhereProduction}, nil).Maybe()
	m.EXPECT().OpenPulls(a, a).Return(nil, nil).Maybe()
	m.EXPECT().PullsOf(a, a).Return(nil, nil).Maybe()
	m.EXPECT().MayClose(a, a).Return(nil).Maybe()
	otherwise[mcpserver.Releases](&m.Mock)
	return m
}

func deliveries(t *testing.T) *mocks.Deliveries {
	m := mocks.NewDeliveries(t)
	m.EXPECT().Get(a, a).Return(nil, delivery.ErrNotFound).Maybe()
	m.EXPECT().CheckHead(a, a, a).Return(nil).Maybe()
	m.EXPECT().Whose(a, a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, reported []string, sha string) (delivery.Belongs, error) {
		return delivery.Belongs{Own: slices.Contains(reported, sha)}, nil
	}).Maybe()
	m.EXPECT().Undeployed(a, a, a).Return(nil, nil).Maybe()
	otherwise[mcpserver.Deliveries](&m.Mock)
	return m
}

func reactions(t *testing.T) *mocks.Reactions {
	m := mocks.NewReactions(t)
	m.EXPECT().ByTask(a, a).Return(nil, nil).Maybe()
	m.EXPECT().Requests(a, a).Return(nil, nil).Maybe()
	otherwise[mcpserver.Reactions](&m.Mock)
	return m
}

// reviewLog has no verdict, and of a task the reports that the scene has.
func (s *scene) reviewLog(t *testing.T) *taskmocks.ReviewLog {
	m := taskmocks.NewReviewLog(t)
	m.EXPECT().ProjectVerdicts(a, a).Return(nil, false, nil).Maybe()
	for _, k := range s.tasks {
		m.EXPECT().TaskHistory(a, k.id).RunAndReturn(func(context.Context, bson.ObjectID) (out []*taskmodel.Comment, _ bool, _ error) {
			for _, c := range k.said() {
				if c.Report != nil {
					out = append(out, c)
				}
			}
			return out, false, nil
		}).Maybe()
	}
	otherwise[task.ReviewLog](&m.Mock)
	return m
}

func wal(t *testing.T) *walmocks.Service {
	m := walmocks.NewService(t)
	m.EXPECT().Read(a, a).Return(nil, nil).Maybe()
	m.EXPECT().Append(a, a).RunAndReturn(func(_ context.Context, in *walapi.AppendInput) (*walmodel.Entry, error) {
		return &walmodel.Entry{ID: bson.NewObjectID(), ProjectKey: in.ProjectKey, Title: in.Title, Body: in.Body}, nil
	}).Maybe()
	otherwise[mcpserver.WAL](&m.Mock)
	return m
}

// hostedReviews starts no session and keeps what was asked for in f.reviews.
func (f *fixture) hostedReviews(t *testing.T) *mocks.HostedReviews {
	m := mocks.NewHostedReviews(t)
	m.EXPECT().ByCodex(a, a).Return(false, nil).Maybe()
	m.EXPECT().ReadyClaude(a, a, a).Return("", nil).Maybe()
	m.EXPECT().Ready(a, a, a).Return(nil).Maybe()
	m.EXPECT().ChangedFiles(a, a).Return(nil, nil).Maybe()
	m.EXPECT().Stop(a, a, a, a).Return(nil).Maybe()
	m.EXPECT().Start(a, a).RunAndReturn(func(_ context.Context, in *runner.CommitReviewStart) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.reviews = append(f.reviews, in)
		return nil
	}).Maybe()
	return m
}

// commitVerdicts: no commit was reviewed.
func commitVerdicts(t *testing.T) *svcmocks.CommitVerdicts {
	m := svcmocks.NewCommitVerdicts(t)
	m.EXPECT().FindReviewVerdicts(a, a).Return(nil, nil).Maybe()
	m.EXPECT().SetReviewSHA(a, a, a).Return(nil).Maybe()
	return m
}

// The parts below are there so that their tools are listed; each call of one fails.

func inbox(t *testing.T) *mocks.Inbox {
	m := mocks.NewInbox(t)
	otherwise[mcpserver.Inbox](&m.Mock)
	return m
}

func merger(t *testing.T) *mocks.Merger {
	m := mocks.NewMerger(t)
	otherwise[mcpserver.Merger](&m.Mock)
	return m
}

func mover(t *testing.T) *mocks.ParentMover {
	m := mocks.NewParentMover(t)
	otherwise[mcpserver.ParentMover](&m.Mock)
	return m
}

func binder(t *testing.T) *mocks.SessionBinder {
	m := mocks.NewSessionBinder(t)
	otherwise[mcpserver.SessionBinder](&m.Mock)
	return m
}

func links(t *testing.T) *taskmocks.LinkQueries {
	m := taskmocks.NewLinkQueries(t)
	otherwise[task.LinkQueries](&m.Mock)
	return m
}
