package taskread

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Limits of an answer: its comment has to fit into one.
const (
	maxItems = 12
	maxText  = 600 // characters of one item
)

// Answer is what the reader of a task says.
type Answer struct {
	Outcome string // model.ReadingReady or model.ReadingBack
	// The four questions.
	Goal, Fit, Size, Done string
	// What the author of the code has to know. Each is required: empty says there is
	// none, nil that the reader did not say.
	States, Races, Tests, OutOfScope []string
	// Points are what has to be settled first; only with ReadingBack.
	Points []string
	// Tier corrects the predicted tier, "" keeps it.
	Tier string
}

// Answer stores what the reader says and writes it as a comment. Sent again after an
// error it finishes the answer that was saved first; once that counts it changes nothing.
// stale: the text changed since it was read, so the answer lets nothing pass. note says
// what became of a corrected tier.
func (s *Service) Answer(ctx context.Context, t *model.Task, id bson.ObjectID, sessionID string, a *Answer) (stale bool, note string, err error) {
	if err = a.check(); err != nil {
		return false, "", err
	}
	saved := t.Reading != nil && (t.Reading.Answer != nil || t.Reading.Outcome != "") // then that one is finished
	if a.Tier != "" && !saved {
		set, terr := s.cfg.Tiers.Active(ctx, t.ProjectID)
		if terr != nil {
			return false, "", fmt.Errorf("read the tier set: %w", terr)
		}
		if _, ok := set.Set.Find(a.Tier); !ok {
			return false, "", errx.Validation(fmt.Sprintf("tier %q is not in the set in force: %s. Nothing was stored", a.Tier, strings.Join(set.Set.Names(), ", ")))
		}
	}
	now, err := s.cfg.Readings.SaveAnswer(ctx, t.ID, id, sessionID, &model.ReadingAnswer{
		Outcome: a.Outcome, Notes: a.Markdown(), Tier: a.Tier, Gen: bson.NewObjectID().Hex(),
	})
	if err != nil {
		return false, "", err
	}
	if now.Reading.Outcome == "" {
		if note, err = s.Finish(ctx, now); err != nil {
			return false, "", fmt.Errorf("the answer is saved, but not all of it is written, send it again: %w", err)
		}
	}
	return now.Reading.Hash != now.TextHash(), note, nil
}

// Finish writes the saved answer of the reading in t: the comment, then the tier, and
// only then the outcome, which lets the task go. Each step can be repeated.
func (s *Service) Finish(ctx context.Context, t *model.Task) (note string, err error) {
	r := t.Reading
	if _, err = s.cfg.Comments.CreateWithID(ctx, r.ID, t.ID.Hex(), r.Answer.Notes, model.CommentProgress); err != nil && !errors.Is(err, task.ErrCommentExists) {
		return "", fmt.Errorf("write the comment: %w", err)
	}
	note = s.correct(ctx, t.ID, r)
	return note, s.cfg.Readings.PublishAnswer(ctx, t.ID, r.ID)
}

// tierTries is how often the tier is written again after the task changed in between.
const tierTries = 3

// correct makes the tier of the answer the predicted one, for the text that was read
// only. The answer stands without it, so a failure is only told. The owner's tier stays
// above it.
func (s *Service) correct(ctx context.Context, taskID bson.ObjectID, r *model.Reading) string {
	const not = "the tier was not corrected: "
	a := r.Answer
	if a.Tier == "" {
		return ""
	}
	for range tierTries {
		t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
		switch {
		case err != nil:
			return not + err.Error()
		case t.Reading == nil || t.Reading.ID != r.ID || t.TextHash() != r.Hash:
			return not + "the text changed since"
		case t.Tier != nil && t.Tier.Owner != "":
			return "the owner set the tier " + t.Tier.Owner + ", so it stays"
		case t.Tier != nil && t.Tier.Predicted == a.Tier:
			return ""
		}
		ok, err := s.cfg.Tiers.RecordReadTier(ctx, t, a.Gen, a.Tier, "corrected by the review of the text, comment "+r.ID.Hex())
		if err != nil {
			return not + err.Error()
		}
		if ok {
			return "the predicted tier is " + a.Tier + " now"
		}
	}
	return not + "somebody changed the task at the same moment"
}

func (a *Answer) check() error {
	for name, text := range map[string]*string{"goal": &a.Goal, "fit": &a.Fit, "size": &a.Size, "done": &a.Done} {
		*text = strings.TrimSpace(*text)
		if *text == "" || utf8.RuneCountInString(*text) > maxText {
			return errx.Validation(fmt.Sprintf("%s is required, max %d characters. Nothing was stored", name, maxText))
		}
	}
	for name, list := range map[string][]string{"states": a.States, "races": a.Races, "tests": a.Tests, "out_of_scope": a.OutOfScope} {
		if list == nil {
			return errx.Validation(name + " is required: an empty list says that you looked and there are none. Nothing was stored")
		}
	}
	all := 0
	for name, list := range map[string][]string{"states": a.States, "races": a.Races, "tests": a.Tests, "out_of_scope": a.OutOfScope, "points": a.Points} {
		if len(list) > maxItems {
			return errx.Validation(fmt.Sprintf("%s has %d items, the limit is %d. Nothing was stored", name, len(list), maxItems))
		}
		for i := range list {
			list[i] = strings.Join(strings.Fields(list[i]), " ")
			if list[i] == "" || utf8.RuneCountInString(list[i]) > maxText {
				return errx.Validation(fmt.Sprintf("an item of %s is empty or over %d characters. Nothing was stored", name, maxText))
			}
		}
		all += len(list)
	}
	switch {
	case a.Outcome != model.ReadingReady && a.Outcome != model.ReadingBack:
		return errx.Validation("outcome is ready or back. Nothing was stored")
	case a.Outcome == model.ReadingBack && len(a.Points) == 0:
		return errx.Validation("back needs points: what has to be settled first. Nothing was stored")
	case a.Outcome == model.ReadingReady && len(a.Points) > 0:
		return errx.Validation("points go with back only. With ready, write notes under states, races, tests or out_of_scope. Nothing was stored")
	case utf8.RuneCountInString(a.Markdown()) > model.MaxCommentBodyLength:
		return errx.Validation(fmt.Sprintf("the answer is over %d characters with its %d items: shorten it. Nothing was stored", model.MaxCommentBodyLength, all))
	}
	return nil
}

// toSettle heads the points of a back.
const toSettle = "To settle first"

// Markdown is the comment. get_task finds it by how it starts.
func (a *Answer) Markdown() string {
	var b strings.Builder
	b.WriteString("## Spec review: " + a.Outcome + "\n")
	for _, p := range [][2]string{{"Goal", a.Goal}, {"Fit", a.Fit}, {"Size", a.Size}, {"Done", a.Done}} {
		b.WriteString("\n- **" + p[0] + ":** " + p[1])
	}
	for _, l := range []struct {
		name  string
		items []string
	}{{toSettle, a.Points}, {"States", a.States}, {"Races", a.Races}, {"Tests", a.Tests}, {"Out of scope", a.OutOfScope}} {
		if l.name == toSettle && len(l.items) == 0 {
			continue
		}
		b.WriteString("\n\n**" + l.name + "**")
		if len(l.items) == 0 {
			b.WriteString("\n- none")
		}
		for _, it := range l.items {
			b.WriteString("\n- " + it)
		}
	}
	return b.String()
}
