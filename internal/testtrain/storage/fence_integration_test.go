//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/utc"
)

const third = "cccccccccccccccccccccccccccccccccccccccc"

// waiting are the commits whose jobs wait for the task.
func (r *rails) waiting(t *testing.T, task bson.ObjectID) (out []string) {
	t.Helper()
	cur, err := r.db.Collection("test_jobs").Find(r.ctx, bson.D{{Key: "taskIDs", Value: task}, {Key: "state", Value: testtrain.Waiting}})
	require.NoError(t, err)
	var js []testtrain.Job
	require.NoError(t, cur.All(r.ctx, &js))
	for i := range js {
		out = append(out, js[i].SHA)
	}
	return out
}

// B stored its trains and stops. C stores its own, queues and cleans up. Then B goes on.
func TestMongo_ALatePlanLeavesTheJobsOfTheNewer(t *testing.T) {
	for name, at := range map[string]func(p *pausing, newer func()){
		"before it queues":    func(p *pausing, newer func()) { p.beforeAdd = newer },
		"before it cleans up": func(p *pausing, newer func()) { p.beforeLeave = newer },
	} {
		for _, last := range []string{third, first} { // first counted before B: A, B, A
			r, task := setupRails(t), bson.NewObjectID()
			r.handOver(t, task, first)
			p := &pausing{}
			at(p, func() { r.handOver(t, task, last) })
			turn := r.begin(t, task)
			slow := *r.plan
			slow.Jobs = p.queue(t, r.Store)
			_, err := slow.Plan(r.ctx, &testtrain.Asked{TenantID: "acme", TaskID: task, Turn: turn, Person: "alice", HandOver: bson.NewObjectID(), Heads: []testtrain.Head{{Repo: "acme/shop", SHA: second}}})
			require.NoError(t, err, name)
			assert.Equal(t, []string{last}, r.waiting(t, task), name)
			assert.Equal(t, []string{last}, r.current(t, task), name)
		}
	}
}

// The clean-up goes by a plan that was read before the commit counted again.
func TestMongo_ALateLeaveSparesNewerJobs(t *testing.T) {
	r, task, other := setupRails(t), bson.NewObjectID(), bson.NewObjectID()
	r.handOver(t, task, first)
	r.handOver(t, task, second)
	old, err := r.trains.Of(r.ctx, "acme", task)
	require.NoError(t, err)
	r.handOver(t, task, first)
	r.handOver(t, other, first)
	require.NoError(t, r.Store.Leave(r.ctx, old))
	assert.Equal(t, []string{first}, r.waiting(t, task))
	old.Gen += 10
	require.NoError(t, r.Store.Leave(r.ctx, old))
	assert.Empty(t, r.waiting(t, task))
	assert.Equal(t, []string{first}, r.waiting(t, other), "another task needs it")
}

// A look finds the job of its commit missing. The commit is replaced before it adds one.
func TestMongo_ALateLookLeavesNothing(t *testing.T) {
	r, task := setupRails(t), bson.NewObjectID()
	r.handOver(t, task, first)
	p, err := r.trains.Of(r.ctx, "acme", task)
	require.NoError(t, err)
	_, err = r.db.Collection("test_jobs").DeleteMany(r.ctx, bson.D{})
	require.NoError(t, err)
	late := &pausing{beforeAdd: func() { r.handOver(t, task, second) }}
	d := &deskOf{}
	l := r.looker(t, d, p)
	l.Jobs = late.results(t, r.Store)
	d.t = inReview()
	_, err = l.Look(r.ctx, "acme", p.Trains[0].ID)
	require.NoError(t, err)
	assert.Equal(t, []string{second}, r.waiting(t, task))

	// The same, and the look stopped before it cleaned up: the next one does.
	_, err = r.Store.Add(r.ctx, &testtrain.Job{TenantID: "acme", OwnerID: "alice", TaskIDs: []bson.ObjectID{task}, Repo: "acme/shop", SHA: first, Kind: "browser", Command: "make e2e", Limit: time.Hour, Gen: p.Gen})
	require.NoError(t, err)
	require.Len(t, r.waiting(t, task), 2)
	step, err := l.Look(r.ctx, "acme", p.Trains[0].ID)
	require.NoError(t, err)
	assert.Equal(t, testtrain.Over, step)
	assert.Equal(t, []string{second}, r.waiting(t, task))
}

// The train counts when the look reads it. What happens before the comment is stored decides.
func TestMongo_ReplacedBeforeTheComment(t *testing.T) {
	for name, c := range map[string]struct {
		does   func(r *rails, task bson.ObjectID) error
		counts bool
	}{
		"nothing": {func(*rails, bson.ObjectID) error { return nil }, true},
		"another is asked for": {func(r *rails, task bson.ObjectID) error {
			_, err := r.trains.Ask(r.ctx, "acme", task, "{}")
			return err
		}, false},
		"a planner begins": {func(r *rails, task bson.ObjectID) error {
			_, err := r.trains.Begin(r.ctx, "acme", task)
			return err
		}, false},
		"replaced and planned": {func(r *rails, task bson.ObjectID) error { return r.whole(task, second) }, false},
		"handed over again":    {func(r *rails, task bson.ObjectID) error { return r.whole(task, first) }, false},
	} {
		r, task := setupRails(t), bson.NewObjectID()
		require.NoError(t, r.whole(task, first))
		p, err := r.trains.Of(r.ctx, "acme", task)
		require.NoError(t, err)
		require.NoError(t, c.does(r, task), name)
		n := &testtrain.Note{ID: bson.NewObjectID(), JobID: bson.NewObjectID()}
		for range 2 { // the second time its answer was lost
			ok, derr := r.trains.Decide(r.ctx, &p.Trains[0], n)
			require.NoError(t, derr, name)
			assert.Equal(t, c.counts, ok, name)
		}
		now, err := r.trains.Of(r.ctx, "acme", task)
		require.NoError(t, err)
		if !c.counts {
			assert.Empty(t, now.Say, name)
			continue
		}
		require.Equal(t, []testtrain.Note{*n}, now.Say, name)
		require.NoError(t, r.trains.Told(r.ctx, "acme", task, n.ID))
		now, err = r.trains.Of(r.ctx, "acme", task)
		require.NoError(t, err)
		assert.True(t, now.Say[0].Told)
	}
}

// whole is a hand-over that is asked for, planned and settled.
func (r *rails) whole(task bson.ObjectID, sha string) error {
	n, err := r.trains.Ask(r.ctx, "acme", task, "{}")
	if err != nil {
		return err
	}
	turn, err := r.trains.Begin(r.ctx, "acme", task)
	if err != nil {
		return err
	}
	if err = r.try(task, sha, turn); err != nil {
		return err
	}
	return r.trains.Settle(r.ctx, "acme", task, n, turn)
}

// B was asked for and nobody plans it, for weeks: neither B nor A gets a review, and A sends
// nothing back.
func TestMongo_AnAskNeverEndsByTime(t *testing.T) {
	r, task, rn, one := setupRails(t), inReview(), machine("alice"), 1
	r.handOver(t, task.ID, first)
	red := r.take(t, rn)
	require.NoError(t, r.Report(r.ctx, rn, red.ID.Hex(), &testtrain.Report{Lease: red.Lease, State: testtrain.Failed, ExitCode: &one}))
	_, err := r.trains.Ask(r.ctx, "acme", task.ID, "{}")
	require.NoError(t, err)
	r.age(t, task.ID, 30*24*time.Hour)
	assert.True(t, r.unplanned(t, task))
	d, reviewed := r.look(t, task.ID)
	assert.False(t, reviewed)
	assert.Empty(t, d.comments)
	assert.Equal(t, task.Status, d.t.Status)

	r.begin(t, task.ID) // a planner that dies ends nothing either
	require.NoError(t, r.trains.Settle(r.ctx, "acme", task.ID, 1, 0))
	task.StatusHistory[0].ChangedAt = utc.Now().Add(-90 * 24 * time.Hour)
	r.age(t, task.ID, 30*24*time.Hour)
	assert.True(t, r.unplanned(t, task))
	d, _ = r.look(t, task.ID)
	assert.Empty(t, d.comments)
}

func TestMongo_LostPlans(t *testing.T) {
	r, ago := setupRails(t), utc.Now().Add(-5*time.Minute)
	asked, begun, fresh, over := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for _, id := range []bson.ObjectID{asked, fresh} {
		for _, input := range []string{`{"person":"$bob"}`, `{"person":"carol"}`} {
			_, err := r.trains.Ask(r.ctx, "acme", id, input)
			require.NoError(t, err)
		}
	}
	r.begin(t, begun)
	require.NoError(t, r.whole(over, first))
	for _, id := range []bson.ObjectID{asked, begun, over} {
		r.age(t, id, 6*time.Minute)
	}
	lost, err := r.trains.Lost(r.ctx, ago)
	require.NoError(t, err)
	require.Len(t, lost, 2)
	assert.ElementsMatch(t, []bson.ObjectID{asked, begun}, []bson.ObjectID{lost[0].TaskID, lost[1].TaskID})
	require.NoError(t, r.trains.Settle(r.ctx, "acme", asked, 1, 0))
	p, err := r.trains.Of(r.ctx, "acme", asked)
	require.NoError(t, err)
	assert.Equal(t, []testtrain.Want{{N: 2, Input: `{"person":"carol"}`}}, p.Wants, "the second is still to be planned")

	_, err = r.db.Collection("test_plans").UpdateByID(r.ctx, fresh, bson.D{{Key: "$unset", Value: bson.D{{Key: "at", Value: ""}}}})
	require.NoError(t, err)
	lost, err = r.trains.Lost(r.ctx, ago)
	require.NoError(t, err)
	assert.Len(t, lost, 3, "one from before the time was noted")
}

// Its note was lost, or it is from before there were tests. The board has it planned.
func TestMongo_AHandOverThatWasNeverNoted(t *testing.T) {
	r, task := setupRails(t), inReview()
	r.named = true
	assert.True(t, r.unplanned(t, task))
	assert.Zero(t, r.asked, "it is on its way")
	task.StatusHistory[0].ChangedAt = utc.Now().Add(-4 * time.Minute)
	assert.True(t, r.unplanned(t, task))
	assert.Equal(t, 1, r.asked)
	r.named = false
	assert.False(t, r.unplanned(t, task), "its repos name no tests")
	r.named, r.board.Ask = true, nil
	assert.True(t, r.unplanned(t, task), "the answer is that of a process that can ask")
	assert.Equal(t, 1, r.asked)
}
