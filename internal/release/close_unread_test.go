package release

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Whatever ends last, iamhero closes no task with something that nobody read. The ok of
// closable() is of minute 3.
func TestUnread(t *testing.T) {
	answered := func(minute int, with string) func(*CloseFacts) {
		return func(f *CloseFacts) {
			when := at(minute)
			f.Task.Questions = []taskmodel.Question{{ID: "Q1", AnsweredAt: &when, AnsweredWith: with}}
		}
	}
	merges := func(with, state string) func(*CloseFacts) {
		return func(f *CloseFacts) {
			answered(4, with)(f)
			f.Task.Questions[0].MergePR = &taskmodel.PullRef{Repo: "acme/app", Number: 1}
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 1, State: state}}
		}
	}
	held := func(kind string, until *time.Time, ended ...int) func(*CloseFacts) {
		return func(f *CloseFacts) {
			f.Task.HeldBy = &taskmodel.HeldReason{Kind: kind, Text: "a week of numbers", Until: until}
			for _, m := range ended {
				f.Task.HeldLog = append(f.Task.HeldLog, taskmodel.HeldChange{At: at(m), Ended: true})
			}
		}
	}
	early, late := at(2), at(5)
	for _, c := range []struct {
		name   string
		change func(*CloseFacts)
		why    string
	}{
		{"nothing came", func(*CloseFacts) {}, ""},
		{"the owner asks for more after the ok", answered(4, taskmodel.AnswerOwn), "the owner answered Q1"},
		{"the owner accepts more work after the ok", answered(4, taskmodel.AnswerRecommended), "the owner answered Q1"},
		{"in the millisecond of the ok", answered(3, taskmodel.AnswerOwn), "the owner answered Q1"},
		{"answered before the ok", answered(2, taskmodel.AnswerOwn), ""},
		{"handed over again after the answer", func(f *CloseFacts) { answered(4, taskmodel.AnswerOwn)(f); f.HandOver = handOver(5) }, ""},
		{"ended by iamhero", answered(4, taskmodel.AnswerMoot), ""},
		{"settled by two models", answered(4, taskmodel.AnswerAgreed), ""},
		{"a yes to the merge that is made", merges(taskmodel.AnswerRecommended, deliverymodel.PRMerged), ""},
		{"own words on the merge", merges(taskmodel.AnswerOwn, deliverymodel.PRMerged), "the owner answered Q1"},
		{"a yes to a merge that was not made", merges(taskmodel.AnswerRecommended, deliverymodel.PRClosed), "the owner answered Q1"},
		{"a measurement is over", held(taskmodel.HeldWindow, &late), "a week of numbers"},
		{"a measurement from before the ok", held(taskmodel.HeldWindow, &early), ""},
		{"a decision came", held(taskmodel.HeldDecision, nil, 4), "nothing was reported or reviewed since"},
		{"a hold by hand, its end is not known", held(taskmodel.HeldOther, nil), "nothing was reported or reviewed since"},
		{"the deploy it waited for", held(taskmodel.HeldDeploy, nil, 4), ""},
		{"the task it waited for", held(taskmodel.HeldTask, nil, 4), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := closable()
			c.change(f)
			got := strings.Join(Unread(f), "; ")
			if c.why == "" {
				assert.Empty(t, got)
				return
			}
			assert.Contains(t, got, c.why)
		})
	}
}
