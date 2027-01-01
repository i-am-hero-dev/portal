package claimwaits_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// held is a waiting task, what is stored after its release, and what binds s1 to it.
type held struct {
	task, after *taskmodel.Task
	release     *taskmodel.WaitRelease
	session     *eventmodel.Session
	open        []eventmodel.Interval // of this task and of another
}

func newHeld(key, what string) *held {
	k := waiting(key, what)
	after := *k
	after.Claim, after.Status = nil, taskmodel.StatusTodo
	after.WaitReleases = []taskmodel.WaitRelease{*taskmodel.NewWaitRelease(k.Claim, "s1")}
	return &held{
		task: k, after: &after, release: &after.WaitReleases[0],
		session: &eventmodel.Session{SessionID: "s1", TaskID: &k.ID, MCPCallers: []string{caller}},
		open:    []eventmodel.Interval{{ID: bson.NewObjectID(), SessionID: "s1", TaskID: k.ID}, {ID: bson.NewObjectID(), SessionID: "s1", TaskID: bson.NewObjectID()}},
	}
}

// ended is what the intervals read once the one of the task is ended.
func (h *held) ended() []eventmodel.Interval {
	at := utc.Now().Add(-time.Second)
	out := []eventmodel.Interval{h.open[0], h.open[1]}
	out[0].To = &at
	return out
}

// releases states a release of the claim of a holder that is busy in s1.
func (r *rig) releases(h *held, a answer) {
	r.holder(caller, orchestrator.Holder{Sessions: []string{"s1"}, BusyIn: "s1"}, nil)
	r.release(h.task, a)
}

// pass is one finish of a release: the call that fails, and what an earlier pass left.
type pass struct {
	fail   string
	answer answer // of the call that fails
	said   bool   // the comment is stored
	ended  bool   // the interval is ended
}

func (p pass) of(call string) answer {
	if p.fail == call {
		return p.answer
	}
	return ok
}

// finishes states the calls of one finish. The release is marked done only when all else went well.
func (r *rig) finishes(h *held, p pass) {
	said := p.of("comment")
	if p.said {
		said = answer{err: task.ErrCommentExists}
	}
	r.comment(h.task, h.release, said)
	r.holder(h.release.HolderID, orchestrator.Holder{Sessions: []string{"s1"}}, nil)
	unbound := r.unbinds(h, p)
	announced := p.of("announce")
	r.announce(h.task, h.release, announced)
	if (said.err == nil || p.said) && unbound && announced.err == nil {
		r.markDone(h.task, h.release, p.of("done"))
	}
}

// unbinds states the calls that end what binds s1, up to the one that fails.
func (r *rig) unbinds(h *held, p pass) bool {
	r.session(h.session, p.of("session").err)
	if p.of("session").err != nil {
		return false
	}
	list := h.open
	if p.ended {
		list = h.ended()
	}
	r.intervals(list, p.of("intervals").err)
	if p.of("intervals").err != nil {
		return false
	}
	r.read(h.after, p.of("read").err)
	if p.of("read").err != nil {
		return false
	}
	r.endBinding(h.session, h.task, p.of("binding"))
	if p.of("binding").err != nil {
		return false
	}
	if p.ended {
		return true
	}
	r.endInterval(h.open[0].ID, p.of("interval"))
	return p.of("interval").err == nil
}
