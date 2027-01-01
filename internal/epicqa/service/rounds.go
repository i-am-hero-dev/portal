package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/repofile"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// Rounds starts QA rounds. It runs in the waiter, because it reads GitHub. All fields are
// required.
type Rounds struct {
	Epics  Epics
	Store  epicqa.Storage
	Merged Merged
	// Repos are the project's confirmed repos, the default first: that one has the app.
	Repos    func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	Models   Workers
	Profiles repofile.GitHub
	// Runner is the person whose machine worked on the task last, "" when none did.
	Runner func(ctx context.Context, taskID bson.ObjectID) (string, error)
	Walks  Walks
	Now    func() time.Time
}

// Workers tells who worked on the tasks or gave an ok on one of them;
// reaction.ErrAuthorUnknown when one of them cannot be named.
type Workers interface {
	Worked(ctx context.Context, tasks []*taskmodel.Task) ([]string, error)
}

// Walks runs the walkers. why says why it cannot be done, "" when it can.
type Walks interface {
	// Ready tells whether a machine of the person in ctx can walk for the project now.
	Ready(ctx context.Context, projectID bson.ObjectID) (why string, err error)
	// Queued reports whether the round has its run.
	Queued(ctx context.Context, r *model.Round) (bool, error)
	// Walk queues the run of the round, once however often it is called. why: that run is
	// over.
	Walk(ctx context.Context, r *model.Round) (why string, err error)
}

// Ask is what a round is started with.
type Ask struct {
	EpicID bson.ObjectID
	Person string // whose machine walks
	// Walker is the model that the owner named, for an epic that every model worked on.
	// "" = iamhero picks one that did none of it.
	Walker string
	// Event: something happened to the epic, nobody asked for a round. One starts only when
	// the epic is finished and its commit or its contract is another than in its last round,
	// however that one ended. Without a round so far there may be none in the answer.
	Event bool
}

// maxTries bounds how often a start gives way to another one.
const maxTries = 3

// Start begins a round and returns it. One that cannot be done is stored as not_run with
// the reason. The round that walks already is returned as it is, and so is the last one
// when nothing changed since: neither the commit nor the contract. A round whose run was
// lost is ended and returned: only another call starts the next one.
func (s *Rounds) Start(ctx context.Context, in *Ask) (*model.Round, error) {
	if in.Walker != "" && !slices.Contains(reaction.Walkers, in.Walker) {
		return nil, errx.Validation("the walker must be one of " + strings.Join(reaction.Walkers, ", "))
	}
	ctx = actor.WithOwner(ctx, in.Person)
	for range maxTries {
		r, err := s.start(ctx, in)
		if !errors.Is(err, epicqa.ErrTaken) {
			return r, err
		}
	}
	return nil, epicqa.ErrTaken
}

func (s *Rounds) start(ctx context.Context, in *Ask) (*model.Round, error) {
	last, err := s.latest(ctx, in.EpicID, false)
	if err != nil {
		return nil, err
	}
	if last != nil && last.State == model.StateWalking {
		end, gerr := s.goOn(ctx, last)
		if gerr != nil || end == nil {
			return last, gerr
		}
		ended, eerr := s.Store.End(ctx, last.ID, end, s.Now())
		if eerr != nil {
			return nil, eerr
		}
		// Not ended here: its result came at this moment, and the round is over as any other.
		if last, err = s.latest(ctx, in.EpicID, false); err != nil || ended && end.State == model.StateNotRun {
			return last, err
		}
	}
	checked, err := s.latest(ctx, in.EpicID, true)
	if err != nil {
		return nil, err
	}
	// Read before the freeze: a record is settled after its task is written, so a filing that
	// is over here has all its subtasks in the contract.
	waits, err := s.filingPending(ctx, in.EpicID)
	if err != nil {
		return nil, err
	}
	p, err := s.freeze(ctx, in, checked)
	if err != nil {
		return nil, err
	}
	if in.Event && (!p.finished || p.sameAs(last) && last.Settles()) {
		return last, nil
	}
	r := p.round
	if p.sameAs(checked) {
		return checked, nil
	}
	if waits {
		return nil, &reaction.NotNow{Why: "the findings of an earlier QA round are still being filed"}
	}
	why, err := s.equip(ctx, in, p)
	if err != nil {
		return nil, err
	}
	if last != nil {
		r.Number = last.Number + 1
	}
	if why != "" {
		now := s.Now()
		r.State, r.Reason, r.EndedAt = model.StateNotRun, why, &now
		if last != nil && last.State == r.State && last.Reason == why && last.SHA == r.SHA && r.Contract.Same(&last.Contract) {
			return last, nil
		}
		return r, s.Store.Add(ctx, r)
	}
	if err = s.Store.Add(ctx, r); err != nil {
		return nil, err
	}
	if why, err = s.Walks.Walk(ctx, r); err != nil || why == "" {
		return r, err
	}
	r.State, r.Reason = model.StateNotRun, why
	_, err = s.Store.End(ctx, r.ID, &model.End{State: r.State, Reason: why}, s.Now())
	return r, err
}

// goOn sees to it that the walking round has its run. It returns how the round ends when
// that run is over without a result, or was never queued and the contract is another now.
func (s *Rounds) goOn(ctx context.Context, r *model.Round) (*model.End, error) {
	queued, err := s.Walks.Queued(ctx, r)
	if err != nil {
		return nil, err
	}
	if !queued {
		epic, _, now, rerr := s.Epics.read(ctx, r.EpicID)
		if rerr != nil {
			return nil, rerr
		}
		if epic.Status == taskmodel.StatusCancelled {
			return &model.End{State: model.StateNotRun, Reason: "the epic was cancelled before the walk could start"}, nil
		}
		if !now.Same(&r.Contract) {
			return &model.End{State: model.StateStale, Reason: "the contract or a subtask changed before the walk could start"}, nil
		}
	}
	why, err := s.Walks.Walk(ctx, r)
	if err != nil || why == "" {
		return nil, err
	}
	return &model.End{State: model.StateNotRun, Reason: why}, nil
}

func (s *Rounds) latest(ctx context.Context, epicID bson.ObjectID, checked bool) (*model.Round, error) {
	r, err := s.Store.Latest(ctx, epicID, checked)
	if errors.Is(err, epicqa.ErrNotFound) {
		return nil, nil //nolint:nilnil // the first round has none before it
	}
	return r, err
}
