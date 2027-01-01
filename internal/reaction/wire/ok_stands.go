package wire

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/followup"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// okStands applies to the verdict that a runner posts what review_task applies to
// that of a session.
type okStands struct {
	Coverage followup.Lookup
	Log      *zap.Logger
	Tasks    interface {
		GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	}
	Comments interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
	Deliveries delivery.Holders
	FollowUps  FollowUps
	Records    reaction.ByTask // nil in a test that has none
}

// apply is a reaction.OKStands: decide, then file the follow-ups. The workflow calls it
// for a verdict that is stored, so only the verdict that won files; a retry files
// nothing twice.
func (s *okStands) apply(ctx context.Context, r *reaction.Record, rv *taskmodel.Review) error {
	_, err := s.decide(ctx, r, rv, true)
	return err
}

// decide changes rv as review_task would and, with file, files its follow-ups. Without
// file it files nothing and says whether a set-aside verdict has follow-ups to file: the
// hub decides before the verdict is stored, and an attempt that loses must leave no task.
func (s *okStands) decide(ctx context.Context, r *reaction.Record, rv *taskmodel.Review, file bool) (bool, error) {
	ctx = asReviewer(ctx, r)
	saved, err := reaction.Snapshot(ctx, s.Records, r.TaskID)
	if err != nil {
		return false, err
	}
	comments, err := s.Comments.FindByTaskID(ctx, r.TaskID)
	if err != nil {
		return false, fmt.Errorf("load the verdicts: %w", err)
	}
	history, err := reaction.WithSaved(ctx, saved, r.TaskID, comments, r.VerdictID())
	if err != nil {
		return false, err
	}
	now := taskmodel.VerdictsNow(history, r.SHA)
	if r.ForRelease { // whatever the commit is to the task by now
		setAside(rv, now, r.SHA)
		return s.fileIf(ctx, file, r, rv)
	}
	of, err := delivery.Whose(ctx, s.Deliveries, r.TaskID, taskmodel.ReportedCommits(comments), r.SHA)
	if err != nil {
		return false, err
	}
	if !of.Own {
		if of.OnMain {
			setAside(rv, now, r.SHA)
			return s.fileIf(ctx, file, r, rv)
		}
		rv.SetAside() // the work of others: its findings are not of this task
		for i := range rv.FollowUps {
			rv.FollowUps[i].CoveredBy = "" // nothing is filed, so nobody checks the key
		}
		return false, nil
	}
	// All runs post under one name, so the author does not tell two of them apart.
	rv.LeavesBack(now, r.SHA, "")
	beside := rv.StandsBeside(comments, r.SHA, "")
	if err = s.resolve(ctx, r, rv); err != nil {
		return false, err
	}
	if file {
		if err = s.file(ctx, r, rv); err != nil {
			return false, err
		}
	}
	if beside {
		rv.SHA = "" // the record beside the ok names no commit
	}
	return false, nil // an own verdict is decided again, and filed, when it is posted
}

// fileIf files the follow-ups of a set-aside verdict now, or says that they are to file.
func (s *okStands) fileIf(ctx context.Context, file bool, r *reaction.Record, rv *taskmodel.Review) (bool, error) {
	if err := s.resolve(ctx, r, rv); err != nil {
		return false, err
	}
	if !file {
		return len(rv.ToFile(0)) > 0, nil
	}
	return false, s.file(ctx, r, rv)
}

// file puts the remaining follow-ups into their task.
func (s *okStands) file(ctx context.Context, r *reaction.Record, rv *taskmodel.Review) error {
	work := rv.ToFile(0)
	if len(work) == 0 {
		return nil
	}
	t, err := s.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return fmt.Errorf("load the task: %w", err)
	}
	key, err := s.FollowUps.FileVerdict(followup.Protect(ctx, rv), t, r.VerdictID(), r.SHA, work)
	if err != nil {
		return fmt.Errorf("file the points as follow-ups: %w", err)
	}
	rv.ApplyFiled(work)
	rv.MarkFiled(key)

	return nil
}

// round is the Round of reaction.Verdicts. A review of a commit of main for the release
// is no round of the task: what is likely now holds the release each time.
func (s *okStands) round(ctx context.Context, r *reaction.Record) (int, error) {
	if r.ForRelease {
		return 1, nil
	}
	comments, err := s.Comments.FindByTaskID(asReviewer(ctx, r), r.TaskID)
	if err != nil {
		return 0, fmt.Errorf("load the verdicts: %w", err)
	}
	of, err := delivery.Whose(ctx, s.Deliveries, r.TaskID, taskmodel.ReportedCommits(comments), r.SHA)
	if err != nil || !of.Own && of.OnMain { // known only now: it is the release's, as in decide
		return 1, err
	}
	return reaction.RoundOf(asReviewer(ctx, r), s.Records, r.TaskID, comments, r.VerdictID())
}

func asReviewer(ctx context.Context, r *reaction.Record) context.Context {
	return actor.Set(tenant.Set(ctx, r.TenantID), actor.Actor{ID: "reviewer", Type: actor.TypeSystem, Name: "reviewer"})
}

// setAside makes rv a verdict on a commit of main for the release alone. An ok that was
// a back takes no back of another reviewer away: then it names no commit.
func setAside(rv *taskmodel.Review, comments []*taskmodel.Comment, sha string) {
	rv.SetAside()
	if !rv.LeavesBack(comments, sha, "") {
		rv.About = sha
	}
}

// Stands is what the verdict of a run needs to know of the others of its task.
type Stands struct{ s *okStands }

// OKStands is the check that review_task applies to the verdict of a session.
func (w Stands) OKStands(ctx context.Context, r *reaction.Record, rv *taskmodel.Review) error {
	return w.s.apply(ctx, r, rv)
}

// Decides is reaction.Decides: OKStands without filing, for the hub's Settle.
func (w Stands) Decides(ctx context.Context, r *reaction.Record, rv *taskmodel.Review) (bool, error) {
	return w.s.decide(ctx, r, rv, false)
}

// File files the follow-ups of a stored set-aside verdict (Effects.File).
func (w Stands) File(ctx context.Context, r *reaction.Record, rv *taskmodel.Review) error {
	return w.s.file(asReviewer(ctx, r), r, rv)
}

// Round is the number that a back on the commit of r would have.
func (w Stands) Round(ctx context.Context, r *reaction.Record) (int, error) { return w.s.round(ctx, r) }

// NewStands builds it for the hub and the waiter.
func NewStands(ses *mg.Session, tasks task.Service, rdb *redis.Client, baseURL string, log *zap.Logger) Stands {
	return Stands{&okStands{Coverage: taskstore.NewMongoStorage(ses, log).FindCoverage, Log: log, Tasks: tasks, Comments: taskstore.NewCommentMongoStorage(ses, log), Deliveries: deliverystore.New(ses), FollowUps: followUps(ses, tasks, rdb, baseURL, log), Records: reaction.NewStore(ses)}}
}

func followUps(ses *mg.Session, tasks task.Service, rdb *redis.Client, baseURL string, log *zap.Logger) *followup.Service {
	links := tasksvc.NewLinkQueryService(taskstore.NewMongoStorage(ses, log))
	return followup.New(tasks, links, followup.NewRedisLock(rdb, log.Named("followup")), baseURL).WithRecords(taskstore.NewMongoStorage(ses, log))
}

func (s *okStands) resolve(ctx context.Context, rec *reaction.Record, rv *taskmodel.Review) error {
	if !followup.NeedsLookup(rv) {
		return nil
	}
	t, err := s.Tasks.GetByID(ctx, rec.TaskID.Hex())
	if err != nil {
		return err
	}

	return followup.Resolve(ctx, t, rv, s.Coverage, true, s.Log)
}
