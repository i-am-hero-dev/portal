package claimwaits_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/claimwaits"
	"iamhero.dev/internal/orchestrator/claimwaits/mocks"
	orchmocks "iamhero.dev/internal/orchestrator/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const caller = "key1#1-2-3"

// rig is a releaser on mocks. A test states every call and its answer, in order.
type rig struct {
	run  *claimwaits.Releaser
	prev *mock.Call

	store    *mocks.Store
	tasks    *mocks.Tasks
	comments *mocks.Comments
	bindings *mocks.Bindings
	holders  *orchmocks.Holders

	released []string // "key:session it is busy in"
	said     []string // the comments that were stored
	told     []bson.ObjectID
	done     []bson.ObjectID // the releases that were marked done
	unbound  []string        // "binding:session", "interval:session"
	as       []string        // who an announced release is told as
}

// answer is what a call returns; took says that its write was made.
type answer struct {
	err  error
	took bool
}

var ok = answer{took: true}

func newRig(t *testing.T) *rig {
	r := &rig{
		store: mocks.NewStore(t), tasks: mocks.NewTasks(t), comments: mocks.NewComments(t),
		bindings: mocks.NewBindings(t), holders: orchmocks.NewHolders(t),
	}
	r.run = &claimwaits.Releaser{Store: r.store, Holders: r.holders, Tasks: r.tasks, Comments: r.comments, Bindings: r.bindings, Log: zap.NewNop()}
	return r
}

// next puts the call after the one stated before it.
func (r *rig) next(c *mock.Call) {
	if r.prev != nil {
		c.NotBefore(r.prev)
	}
	r.prev = c
}

func (r *rig) parked(tasks ...*taskmodel.Task) {
	r.next(r.store.EXPECT().ParkedClaims(mock.Anything, mock.Anything, mock.Anything).Return(tasks, nil).Once())
}

func (r *rig) undone(tasks ...*taskmodel.Task) {
	r.next(r.store.EXPECT().UndoneWaitReleases(mock.Anything).Return(tasks, nil).Once())
}

func (r *rig) holder(id string, h orchestrator.Holder, err error) {
	r.next(r.holders.EXPECT().Holder(mock.Anything, id, mock.Anything).Return(&h, err).Once())
}

func (r *rig) release(k *taskmodel.Task, a answer) {
	r.next(r.tasks.EXPECT().ReleaseWait(mock.Anything, k, "s1").RunAndReturn(func(_ context.Context, seen *taskmodel.Task, session string) error {
		if a.took {
			r.released = append(r.released, seen.Key+":"+session)
		}
		return a.err
	}).Once())
}

func (r *rig) comment(k *taskmodel.Task, w *taskmodel.WaitRelease, a answer) {
	r.next(r.comments.EXPECT().CreateWithID(mock.Anything, w.ID, k.ID.Hex(), mock.Anything, taskmodel.CommentSystem).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, _, body, _ string) (*taskmodel.Comment, error) {
			if a.took {
				r.said = append(r.said, body)
			}
			return nil, a.err
		}).Once())
}

func (r *rig) session(s *eventmodel.Session, err error) {
	r.next(r.bindings.EXPECT().FindSession(mock.Anything, "s1").Return(s, err).Once())
}

func (r *rig) intervals(list []eventmodel.Interval, err error) {
	r.next(r.bindings.EXPECT().IntervalsForSession(mock.Anything, "s1").Return(list, err).Once())
}

func (r *rig) read(k *taskmodel.Task, err error) {
	r.next(r.tasks.EXPECT().GetByID(mock.Anything, k.ID.Hex()).Return(k, err).Once())
}

func (r *rig) endBinding(s *eventmodel.Session, k *taskmodel.Task, a answer) {
	r.next(r.bindings.EXPECT().EndBinding(mock.Anything, s, k.ID).RunAndReturn(func(_ context.Context, seen *eventmodel.Session, _ bson.ObjectID) error {
		if a.took {
			r.unbound = append(r.unbound, "binding:"+seen.SessionID)
		}
		return a.err
	}).Once())
}

func (r *rig) endInterval(id bson.ObjectID, a answer) {
	of := mock.MatchedBy(func(iv *eventmodel.Interval) bool { return iv.ID == id })
	r.next(r.bindings.EXPECT().EndInterval(mock.Anything, of, mock.Anything).RunAndReturn(func(_ context.Context, iv *eventmodel.Interval, _ time.Time) error {
		if a.took {
			r.unbound = append(r.unbound, "interval:"+iv.SessionID)
		}
		return a.err
	}).Once())
}

func (r *rig) announce(k *taskmodel.Task, w *taskmodel.WaitRelease, a answer) {
	r.next(r.tasks.EXPECT().AnnounceWaitRelease(mock.Anything, k.ID, w).RunAndReturn(func(ctx context.Context, _ bson.ObjectID, got *taskmodel.WaitRelease) error {
		r.as = append(r.as, tenant.MustGet(ctx)+" "+actor.Owner(ctx)+" "+string(actor.FromContext(ctx, "").Type))
		if a.took {
			r.told = append(r.told, got.ID)
		}
		return a.err
	}).Once())
}

func (r *rig) markDone(k *taskmodel.Task, w *taskmodel.WaitRelease, a answer) {
	r.next(r.store.EXPECT().WaitReleaseDone(mock.Anything, k.ID, w.ID).RunAndReturn(func(_ context.Context, _, id bson.ObjectID) error {
		if a.took {
			r.done = append(r.done, id)
		}
		return a.err
	}).Once())
}

// waiting is a critical task whose claim waits.
func waiting(key, what string) *taskmodel.Task {
	now := utc.Now()
	return &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", Key: key, Status: taskmodel.StatusInProgress, Priority: taskmodel.PriorityCritical,
		Claim: &taskmodel.Claim{OwnerID: "bob", ActorID: caller, ActorName: "claude", ClaimedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
			Waits: &taskmodel.ClaimWait{For: what, At: now.Add(-16 * time.Minute)}}}
}
