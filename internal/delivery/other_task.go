package delivery

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

// Holders is what Whose reads.
type Holders interface {
	Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
	Holding(ctx context.Context, sha string) ([]model.Delivery, error)
}

// Belongs says what a commit is to a task. The zero value: nothing ties the two.
type Belongs struct {
	// Own: a report of the task names the commit, or it is the last commit of the pull
	// request of the task's own branch. Only such a commit is reviewed for the task.
	Own bool
	// OnMain: it is not Own, but on the main branch with the task in its message. The
	// release may wait for a review of it, which decides nothing about the task.
	OnMain bool
	// Elsewhere: it is known on the branch of others. Of is their task, "" when the
	// branch names none.
	Elsewhere bool
	Of        string
}

// Whose tells what the full commit id sha is to the task taskID. reported are the
// commits that the reports of the task name: only a full id counts, because more than one
// commit can begin with the same digits.
func Whose(ctx context.Context, s Holders, taskID bson.ObjectID, reported []string, sha string) (Belongs, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if Reported(reported, sha) {
		return Belongs{Own: true}, nil
	}
	rec, err := s.Find(ctx, taskID)
	if errors.Is(err, ErrNotFound) {
		rec, err = &model.Delivery{}, nil
	}
	if err != nil {
		return Belongs{}, fmt.Errorf("load the delivery record: %w", err)
	}
	if rec.IsOwnHead(sha) {
		return Belongs{Own: true}, nil
	}
	out := Belongs{OnMain: rec.OnMain(sha)}
	out.Of, out.Elsewhere = rec.Elsewhere(sha)
	if out.Of != "" || out.OnMain || rec.WasOwn(sha) {
		return out, nil
	}
	all, err := s.Holding(ctx, sha)
	if err != nil {
		return Belongs{}, err
	}
	for i := range all {
		if o := &all[i]; o.TaskID != taskID && o.WasOwn(sha) {
			out.Elsewhere, out.Of = true, o.TaskKey
		}
	}
	return out, nil
}

// Reported: one of the reported commits is sha, by its full id.
func Reported(reported []string, sha string) bool {
	return sha != "" && slices.ContainsFunc(reported, func(r string) bool { return strings.EqualFold(strings.TrimSpace(r), sha) })
}
