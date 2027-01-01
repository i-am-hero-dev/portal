package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

const (
	// freeFor is how long a task waits for the session that got it, which was free.
	freeFor = time.Hour
	// maxChanges is how often in one look a back may change under the hand-out.
	maxChanges = 3
)

// Why nobody gets a back now. They are in the ids of the comments: never change one.
const (
	noneListed  = "none-listed"
	unreachable = "unreachable"
	allBusy     = "all-busy"
	allHadIt    = "all-had-it"
	broke       = "failed"
)

const sentBackText = "A review sent this task back, and nobody has it now. "

var reasonTexts = map[string]string{
	noneListed:  sentBackText + "No session for tasks in the orchestrator settings of the project is open, or all of them wait for a usage limit. The first one that is open gets it.",
	unreachable: sentBackText + "The sessions for tasks look open, but iamhero cannot reach any of them: is the runner on their computer running? It is tried again within 15 minutes, or when the run of the orchestrator that is going ends.",
	allBusy:     sentBackText + "No session for tasks is free: each has other work, or its computer cannot be reached. The first one that is free gets it; iamhero looks every minute.",
	allHadIt:    sentBackText + "Every open session for tasks gave it away or got it 3 times, so nobody gets it by itself any more. Open another session, or assign it by hand.",
	broke:       "A review sent this task back, and iamhero could not hand it out because of an error on its side: nobody has it, or its session did not get the message yet. It tries again in a minute, or when the run of the orchestrator that is going ends.",
}

// reasonText is the text of the reason, which names a review only when one sent it back.
func reasonText(u *orchestrator.UnheldBack, reason string) string {
	if !u.Conflict {
		return reasonTexts[reason]
	}
	return strings.Replace(reasonTexts[reason], "A review sent this task back", "The pull request of this task conflicts with its base branch", 1)
}

// errReserved: a session that looked free is kept by another look, which may be giving it this
// very task. So there is neither a session nor a reason yet.
var errReserved = errors.New("another look is giving a task to a session")

// handing is one look at the backs. able and free are the sessions left for it, away those
// that could not be reached during it.
type handing struct {
	out        orchestrator.HandOuts
	able, free []string
	away       []string
	reserved   []string // left out because another look keeps them
	busy       bool     // a back stays with nobody because no session is free
	// reread returns the back of the task as it is stored now, nil when somebody has the
	// task or it is no back any more.
	reread func(ctx context.Context, taskID bson.ObjectID) (*orchestrator.UnheldBack, error)
	// reserve keeps the session for this look, false when another one does.
	reserve func(ctx context.Context, session string) (bool, error)
	// fits is nil while the session can take a task and has no other work than mine, and
	// errSessionTaken when not; idle leaves out whether it waits for a usage limit.
	fits, idle func(ctx context.Context, session string, mine bson.ObjectID) error
}

// settle gives u to a session and returns it, or says on the task why not. "" without an
// error: the reason is written, or somebody else has the task. A session that cannot be
// reached is passed over. When the task changed since it was read, it is read again: that
// another write came first does not say that somebody has it.
func (h *handing) settle(ctx context.Context, u *orchestrator.UnheldBack) (string, error) {
	for changes := 0; ; {
		to, err := h.step(ctx, u)
		switch {
		case errors.Is(err, orchestrator.ErrPending): // no fault: a later look hands it out
			return "", err
		case errors.Is(err, orchestrator.ErrNotReached): // its assignment is gone
			u.Unsent = false
			h.able, h.free, h.away = without(h.able, to), without(h.free, to), append(h.away, to)
			continue
		case errors.Is(err, errSessionTaken) && !errors.Is(err, orchestrator.ErrTakenMeanwhile): // it is busy now, the next free one gets it
			h.free = without(h.free, to)
			continue
		case !errors.Is(err, orchestrator.ErrTakenMeanwhile):
			if to != "" { // after an error it may have the task all the same
				h.free = without(h.free, to)
			}
			return to, err
		}
		if changes++; changes > maxChanges {
			return "", err
		}
		fresh, err := h.reread(ctx, u.Task.ID)
		if err != nil || fresh == nil {
			return "", err
		}
		*u = *fresh
		if err := h.out.Held(ctx, u.Task); err != nil {
			return "", err // before a session is chosen, reserved or a reason written
		}
	}
}

// step makes one try with one session and returns it, or writes the reason. The session is
// asked again right before the write and right after it: it is given a back only while it
// has nothing else to do.
func (h *handing) step(ctx context.Context, u *orchestrator.UnheldBack) (to string, err error) {
	if u.Unsent {
		to = u.Task.Assignment.SessionID
		u.Recheck = func(ctx context.Context, t *taskmodel.Task) error {
			err := h.idle(ctx, to, t.ID)
			if errors.Is(err, errSessionTaken) {
				return orchestrator.ErrTakenMeanwhile.Wrap(err) // taken back, and handed out anew
			}
			return err
		}
		return to, h.out.Send(ctx, u)
	}
	to, reason := h.choose(u)
	switch {
	case to == "" && reason == allBusy && slices.ContainsFunc(h.reserved, u.Can):
		return "", errReserved
	case to == "":
		h.busy = h.busy || reason == allBusy
		return "", h.out.Say(ctx, u, reason, reasonText(u, reason))
	}
	mine, err := h.reserve(ctx, to)
	if err != nil {
		return "", err // nothing was written
	}
	if !mine {
		h.reserved = append(h.reserved, to)
		return to, errSessionTaken
	}
	return to, h.out.Give(ctx, &orchestrator.HandOut{
		UnheldBack: u, SessionID: to, For: freeFor,
		Check: func(ctx context.Context, _ *taskmodel.Task) error { return h.fits(ctx, to, bson.ObjectID{}) },
		After: func(ctx context.Context, t *taskmodel.Task) error { return h.fits(ctx, to, t.ID) },
	})
}

// choose returns the free session for u, or "" and the reason. The author comes first, but
// not after its last try: it would keep the task from everybody for good. A busy session
// gets nothing, also the author: the back would wait behind its other work while another
// session goes free.
func (h *handing) choose(u *orchestrator.UnheldBack) (to, reason string) {
	if a := u.Author; a.AuthorFirst() && u.Can(a.SessionID) && slices.Contains(h.free, a.SessionID) {
		return a.SessionID, ""
	}
	// The free one that had it the fewest times.
	if to = least(h.free, u, func(id string) int { return u.Tries[id] }); to != "" {
		return to, ""
	}
	switch {
	case slices.ContainsFunc(h.able, u.Can):
		return "", allBusy
	case len(h.able) > 0:
		return "", allHadIt
	case len(h.away) > 0:
		return "", unreachable
	}
	return "", noneListed
}

// least returns the first of the sessions that may get u with the smallest count, "" for none.
func least(ids []string, u *orchestrator.UnheldBack, count func(id string) int) (to string) {
	for _, id := range ids {
		if u.Can(id) && (to == "" || count(id) < count(to)) {
			to = id
		}
	}
	return to
}

func without(ids []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(o string) bool { return o == id })
}
