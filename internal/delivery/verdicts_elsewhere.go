package delivery

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Holder finds the records that have any of the commits: as one of theirs, as a pull
// request head or under one.
type Holder interface {
	HoldingAny(ctx context.Context, shas []string) ([]model.Delivery, error)
}

// Filed reads the verdicts written on tasks, without those about work that is not theirs.
type Filed interface {
	Verdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*taskmodel.Comment, error)
}

// Others is what other tasks know about the work of one task.
type Others struct {
	// Verdicts are their oks on a commit or on an end of its lines, and their backs on any
	// commit of these lines or on none.
	Verdicts []*taskmodel.Comment
	// Lines are the task's own and those of other records that have one of its commits.
	Lines []taskmodel.Line
}

// Elsewhere reads it for all commits of the task at once, so that an answer to one commit
// is seen while another is asked about. rec is the task's record, nil without one; named
// are the commits that its comments or the caller name.
func Elsewhere(ctx context.Context, records Holder, filed Filed, taskID bson.ObjectID, rec *model.Delivery, named []string) (Others, error) {
	var out Others
	if rec != nil {
		out.Lines = Lines(rec)
	}
	work := addNew(addNew(nil, named), commitsOf(out.Lines))
	if len(work) == 0 {
		return out, nil
	}
	holding, err := records.HoldingAny(ctx, work)
	if err != nil {
		return out, fmt.Errorf("find who else has the commits: %w", err)
	}
	var ids []bson.ObjectID
	var theirs []taskmodel.Line
	held := map[bson.ObjectID][]string{} // the commits of the work that each other task has
	for i := range holding {
		if id := holding[i].TaskID; id != taskID && !slices.Contains(ids, id) {
			ids = append(ids, id)
			of := taskmodel.LinesWith(Lines(&holding[i]), work)
			theirs, held[id] = append(theirs, of...), commitsOf(of)
		}
	}
	// A third task may hold only a commit that the lines of the others brought in.
	if more := addNew(slices.Clone(work), commitsOf(theirs))[len(work):]; len(more) > 0 {
		third, err := records.HoldingAny(ctx, more)
		if err != nil {
			return out, fmt.Errorf("find who else has the lines: %w", err)
		}
		for i := range third {
			if id := third[i].TaskID; id != taskID && !slices.Contains(ids, id) {
				ids = append(ids, id)
				held[id] = commitsOf(taskmodel.LinesWith(Lines(&third[i]), more))
			}
		}
		work = append(work, more...)
	}
	out.Lines = joined(append(out.Lines, theirs...))
	if len(ids) == 0 {
		return out, nil
	}
	said, err := filed.Verdicts(ctx, ids)
	if err != nil {
		return out, fmt.Errorf("load the verdicts of other tasks: %w", err)
	}
	out.Verdicts = borrowed(said, out.Lines, named, work, held)
	return out, nil
}

// commitsOf lists what the lines have, with the work that their pull requests were made for.
func commitsOf(lines []taskmodel.Line) []string {
	var out []string
	for i := range lines {
		out = append(append(out, lines[i].Ends...), lines[i].Commits...)
		for _, sha := range []string{lines[i].Work, lines[i].Landed} {
			if sha != "" {
				out = append(out, sha)
			}
		}

	}
	return out
}

func addNew(to, shas []string) []string {
	seen := make(map[string]bool, len(to)+len(shas))
	for _, sha := range to {
		seen[sha] = true
	}
	for _, sha := range shas {
		if sha != "" && !seen[sha] {
			seen[sha] = true
			to = append(to, sha)
		}
	}
	return to
}
