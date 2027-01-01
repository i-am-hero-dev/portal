package filing

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// gapTries is how often a gap is written again when another asker moved the epic's
// questions between the read and the write.
const gapTries = 5

func asSystem(ctx context.Context) context.Context {
	return actor.Set(ctx, actor.Actor{ID: "epic-qa", Type: actor.TypeSystem, Name: "epic QA"})
}

// Write writes and files the next Batch pending records. When the epic changed since the
// round, nothing is written and the rest is cancelled. One record that fails does not stop
// the others; the step is tried again with the error.
func (f *Filer) Write(ctx context.Context, roundID bson.ObjectID) (Step, error) {
	ctx = asSystem(ctx)
	r, err := f.Rounds.ByID(ctx, roundID)
	if err != nil {
		return Step{}, err
	}
	early := f.deliverOwed(ctx, r, nil) // before anything that may use all the time of the step
	pending := r.Pending()
	if len(pending) == 0 {
		return Step{}, nil
	}
	why, err := f.Changed(ctx, r)
	if err != nil {
		return Step{}, err
	}
	if why != "" {
		return f.cancel(ctx, r, why, early)
	}
	// The mark was skipped for a change that was undone since: the epic moves first.
	if r.MarkOwed {
		owed, err := f.Mark(ctx, r)
		if err != nil {
			return Step{}, err
		}
		if owed {
			return Step{}, errx.Conflict("the epic changed while its mark was looked at: tried again")
		}
	}
	// Up to Batch records are written; a failed one does not count, so it starves no other. It may
	// have written its destination, so the epic is looked at again after every Batch records tried.
	var errs []error
	for i, written := 0, 0; i < len(pending) && written < Batch; i++ {
		if i > 0 && i%Batch == 0 {
			if why, err = f.Changed(ctx, r); err != nil {
				return f.left(ctx, roundID, errors.Join(append(errs, err)...), early)
			}
			if why != "" {
				return f.cancel(ctx, r, why, early)
			}
		}
		fd := r.Finding(pending[i].Key)
		if fd == nil {
			errs = append(errs, fmt.Errorf("the round has no finding %q", pending[i].Key))
			continue
		}
		if err := f.write(ctx, r, fd, pending[i]); err != nil {
			errs = append(errs, err)
			continue
		}
		written++
	}
	return f.left(ctx, roundID, errors.Join(errs...), early)
}

func (f *Filer) write(ctx context.Context, r *model.Round, fd *model.Finding, rec model.Filing) error {
	if fd.Kind == model.KindGap {
		return f.ask(ctx, r, fd)
	}
	if rec.Carried { // it has its task already, unless its first filing was cancelled
		t, err := f.Tasks.FindByFinding(ctx, fd.Key)
		if err == nil {
			return f.reopen(ctx, r, t, rec)
		}
		if !errors.Is(err, task.ErrTaskNotFound) {
			return err
		}
	}
	in := &task.CreateInput{
		ProjectID: r.ProjectID.Hex(), Title: Title(r, fd), Description: Description(r, fd, f.BaseURL),
		Type: taskmodel.TypeBug, Priority: taskmodel.PriorityMedium, Code: task.ByCode{Finding: fd.Key, FindingRound: &r.ID},
	}
	if fd.Kind == model.KindDefect {
		in.ParentTaskID = r.EpicID.Hex()
	} else { // an idea: no parent, so it never counts as a subtask
		in.Code.Someday, in.Type = true, taskmodel.TypeFeature
		in.Links = []taskmodel.Link{{Kind: taskmodel.LinkOther, Title: r.EpicKey, URL: f.BaseURL + "/t/" + r.EpicKey, Note: "the epic whose QA round had this idea"}}
	}
	t, err := f.Tasks.Create(ctx, in)
	if err != nil {
		// Only a task of this tenant with this key is the one that was refused for it: a
		// duplicate of another index (the number of the task) is an error like any other.
		found, ferr := f.Tasks.FindByFinding(ctx, fd.Key)
		if ferr != nil {
			return fmt.Errorf("create the task of %s: %w", fd.Key, err)
		}
		// The service takes a task back when its project is gone. A task that somebody
		// deleted keeps its record.
		if found.DeletedAt != nil && errors.Is(err, project.ErrProjectNotFound) {
			return f.settle(ctx, r, fd.Key, &model.Filing{State: model.FilingCancelled, Reason: ReasonProjectDeleted})
		}
		t = found
	}
	return f.settle(ctx, r, fd.Key, &model.Filing{State: model.FilingFiled, TaskID: &t.ID})
}

// ask adds the gap's question to the epic in one conditional write, and reads the epic again
// when it did not match: the gap is there (filed), it can never be (cancelled), or somebody
// else asked meanwhile (again).
func (f *Filer) ask(ctx context.Context, r *model.Round, fd *model.Finding) error {
	for range gapTries {
		epic, err := f.Tasks.FindByIDWithDeleted(ctx, r.EpicID)
		if err != nil {
			return fmt.Errorf("read the epic: %w", err)
		}
		if q := gapQuestion(epic, fd.Key); q != "" {
			return f.settle(ctx, r, fd.Key, &model.Filing{State: model.FilingFiled, EpicID: &epic.ID, QuestionID: q})
		}
		if why := never(epic, model.KindGap); why != "" {
			return f.settle(ctx, r, fd.Key, &model.Filing{State: model.FilingCancelled, Reason: why})
		}
		q := Question(r, fd, epic.QuestionSeq+1, f.Now())
		ok, err := f.Tasks.AddGapQuestion(ctx, epic.ID, epic.QuestionSeq, q)
		if err != nil {
			return err
		}
		if ok {
			return f.settle(ctx, r, fd.Key, &model.Filing{State: model.FilingFiled, EpicID: &epic.ID, QuestionID: q.ID})
		}
	}
	return errx.Conflict("the questions of the epic kept changing: the gap is asked again later")
}
