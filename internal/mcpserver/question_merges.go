package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

var (
	pullName   = regexp.MustCompile(`^([A-Za-z0-9._-]+/[A-Za-z0-9._-]+)#([1-9][0-9]{0,8})$`)
	pullNumber = regexp.MustCompile(`(?i)(?:#|/pull/|\bPR\s+|\bpull request\s+)([1-9][0-9]{0,8})\b`)
)

// asksNoMerge is merge_pr of a question that only mentions a pull request.
const asksNoMerge = "none"

// mergesAsked returns the pull request that each question asks to merge. It has to be an
// open one of the task. A question that names the number of one anywhere, without saying
// whether it asks for the merge, is refused: nothing would end it after the merge.
func (s *Server) mergesAsked(ctx context.Context, t *taskmodel.Task, qs []QuestionIn) ([]*taskmodel.PullRef, error) {
	out := make([]*taskmodel.PullRef, len(qs))
	if !slices.ContainsFunc(qs, func(q QuestionIn) bool { return q.MergePR != "" || pullNumber.MatchString(words(&q)) }) {
		return out, nil
	}
	rec, err := s.deliveryOf(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	for i := range qs {
		q, label := &qs[i], fmt.Sprintf("question %d", i+1)
		named := strings.TrimSpace(q.MergePR)
		switch {
		case named == asksNoMerge:
		case named != "" && taskmodel.CleanQuestionText(q.Answer) != "":
			return nil, errx.Validation(label + ": merge_pr is for an open question, and this one has its answer. Nothing was stored")
		case named != "" && (q.Publish != nil || len(q.Commits) > 0):
			// The merge would end the question, and with it the other decision.
			return nil, errx.Validation(label + ": merge_pr cannot go with publish or commits: ask them as separate questions. Nothing was stored")
		case named != "":
			p, perr := openPull(rec, named)
			if perr != nil {
				return nil, errx.Validation(label + ": " + perr.Error() + ". Nothing was stored")
			}
			why, rerr := s.notReady(ctx, t, rec, p)
			if rerr != nil {
				return nil, rerr
			}
			if why != "" {
				return nil, errx.Validation(label + ": " + named + ": " + why + ". Nothing was stored")
			}
			out[i] = &taskmodel.PullRef{Repo: p.Repo, Number: p.Number, Head: p.HeadSHA}
		case taskmodel.CleanQuestionText(q.Answer) == "":
			if p := mentioned(rec, words(q)); p != nil {
				return nil, errx.Validation(fmt.Sprintf("%s names pull request #%d, which is open. Nothing was stored. When you ask for its merge, add \"merge_pr\":\"%s#%d\": the merge then ends the question. When you ask for something else, add \"merge_pr\":\"%s\"", label, p.Number, p.Repo, p.Number, asksNoMerge))
			}
		}
	}
	return out, nil
}

// deliveryOf is an empty record for a task that GitHub told nothing about.
func (s *Server) deliveryOf(ctx context.Context, id bson.ObjectID) (*deliverymodel.Delivery, error) {
	if s.cfg.Deliveries == nil {
		return &deliverymodel.Delivery{}, nil
	}
	rec, err := s.cfg.Deliveries.Get(ctx, id)
	if errors.Is(err, delivery.ErrNotFound) {
		return &deliverymodel.Delivery{}, nil
	}
	return rec, err
}

func openPull(rec *deliverymodel.Delivery, name string) (*deliverymodel.PR, error) {
	m := pullName.FindStringSubmatch(name)
	if m == nil {
		return nil, errors.New("merge_pr is owner/repo#12, or none")
	}
	number, err := strconv.Atoi(m[2])
	if err != nil {
		return nil, errors.New("merge_pr has no number of a pull request")
	}
	p := rec.FindPR(m[1], number)
	switch {
	case p == nil || p.Fork:
		return nil, fmt.Errorf("%s is no pull request of this task (get_delivery lists them)", name)
	case p.State != deliverymodel.PROpen:
		return nil, fmt.Errorf("%s is %s, there is nothing to merge", name, p.State)
	}
	return p, nil
}

// words are the parts of a question that may name what it asks for. tried only says what
// was looked at.
func words(q *QuestionIn) string {
	return strings.Join([]string{q.Text, q.OwnerHands, q.Recommended, q.Why}, "\n")
}

func mentioned(rec *deliverymodel.Delivery, text string) *deliverymodel.PR {
	for _, m := range pullNumber.FindAllStringSubmatch(text, -1) {
		for _, p := range rec.OpenPRs() {
			if strconv.Itoa(p.Number) == m[1] {
				return p
			}
		}
	}
	return nil
}
