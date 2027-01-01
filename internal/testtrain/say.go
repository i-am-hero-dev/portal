package testtrain

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// maxNotes is how many decided comments a plan keeps, the newest.
const maxNotes = 200

// Note is a comment on the end of a job that was decided while its commit counted. It is
// said also when the commit is replaced right after that, or the process stops.
type Note struct {
	ID    bson.ObjectID `bson:"id"` // of the comment, see onceID
	JobID bson.ObjectID `bson:"jobID"`
	Told  bool          `bson:"told"`
}

func (p *Plan) decided(id bson.ObjectID) bool {
	return slices.ContainsFunc(p.Say, func(n Note) bool { return n.ID == id })
}

// decide has the task hear about the jobs that ended. False: the train does not count.
func (l *Looker) decide(ctx context.Context, tr *Train, p *Plan, js jobs) (bool, error) {
	added := false
	for _, k := range tr.names() {
		j := js[k]
		if j == nil || j.EndedAt == nil {
			continue
		}
		n := &Note{ID: onceID(tr.TaskID, j.ID), JobID: j.ID}
		if p.decided(n.ID) {
			continue
		}
		if ok, err := l.Trains.Decide(ctx, tr, n); err != nil || !ok {
			return false, err
		}
		added = true
	}
	if !added {
		return l.counts(ctx, tr)
	}
	_, now, err := l.Trains.Train(ctx, tr.TenantID, tr.ID)
	if err != nil {
		return false, err
	}
	return true, l.say(ctx, now)
}

// say writes the comments that were decided and are not there yet.
func (l *Looker) say(ctx context.Context, p *Plan) error {
	for i := range p.Say {
		n := &p.Say[i]
		if n.Told {
			continue
		}
		j, err := l.Jobs.Get(ctx, p.TenantID, n.JobID)
		if err != nil && !errors.Is(err, ErrNoJob) { // without the job there is nothing to say
			return err
		}
		if err == nil {
			if err = l.Tasks.CommentTests(ctx, p.TaskID, n.ID, comment(j, l.Link(j))); err != nil {
				return fmt.Errorf("comment on the tests: %w", err)
			}
		}
		if err = l.Trains.Told(ctx, p.TenantID, p.TaskID, n.ID); err != nil {
			return err
		}
	}
	return nil
}
