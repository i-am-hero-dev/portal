package release

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func closable() *CloseFacts {
	return &CloseFacts{
		Task: &taskmodel.Task{Key: "DEMO-A", Status: taskmodel.StatusReview},
		Delivery: &deliverymodel.Delivery{Commits: []deliverymodel.Commit{
			{Repo: "acme/app", SHA: sha("a"), At: at(1)}, {Repo: "acme/app", SHA: sha("b"), At: at(2)},
		}},
		Verdicts: []Verdict{{SHA: "bbbbbbb", OK: true, At: at(3)}},
	}
}

func handOver(minute int, commits ...string) *taskmodel.Comment {
	r := &taskmodel.Report{}
	for _, c := range commits {
		r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: c})
	}
	return &taskmodel.Comment{Report: r, CreatedAt: at(minute)}
}

func TestNotClosable(t *testing.T) {
	scenario := func(tag, result string) func(*CloseFacts) {
		return func(f *CloseFacts) {
			f.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: tag}}
			if result != "" {
				f.Task.LastAnswers = []taskmodel.ScenarioResult{{ID: "S1", Result: result}}
			}
		}
	}
	judged := func(tag, result, verdict string) func(*CloseFacts) {
		return func(f *CloseFacts) {
			scenario(tag, result)(f)
			f.Task.Verdicts = []taskmodel.ScenarioVerdict{{ID: "S1", Verdict: verdict}}
		}
	}
	const noAnswer, noOK = "has no answer that passes", "has no ok review"
	for _, c := range []struct {
		name   string
		change func(*CloseFacts)
		why    string // "" = may be closed
	}{
		{"last commit accepted", func(*CloseFacts) {}, ""},
		{"not in review", func(f *CloseFacts) { f.Task.Status = taskmodel.StatusInProgress }, "not in review"},
		{"an ok put it back in review", func(f *CloseFacts) {
			f.Task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: at(1)}, {To: taskmodel.StatusInProgress, ChangedAt: at(2)}, {To: taskmodel.StatusReview, ChangedAt: at(4), Auto: true}}
		}, ""},
		{"handed over after the ok", func(f *CloseFacts) {
			f.Task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: at(4)}}
		}, "handed over again"},
		{"no review", func(f *CloseFacts) { f.Verdicts = nil }, "nobody reviewed it"},
		{"ok of an older commit", func(f *CloseFacts) { f.Verdicts[0].SHA = sha("a") }, "bbbbbbbb " + noOK},
		{"ok that names no commit", func(f *CloseFacts) { f.Verdicts[0].SHA = "" }, noOK},
		{"sent back after the ok", func(f *CloseFacts) { f.Verdicts = append(f.Verdicts, Verdict{SHA: sha("b"), At: at(4)}) }, "sent it back"},
		{"accepted after a back", func(f *CloseFacts) { f.Verdicts = append(f.Verdicts, Verdict{SHA: sha("a"), At: at(2)}) }, ""},
		{"another repo has a later commit", func(f *CloseFacts) {
			f.Delivery.Commits = append(f.Delivery.Commits, deliverymodel.Commit{Repo: "acme/lib", SHA: sha("c"), At: at(1)})
		}, "cccccccc " + noOK},
		{"squash merge of an accepted pull request", func(f *CloseFacts) {
			f.Delivery.Commits = append(f.Delivery.Commits, deliverymodel.Commit{Repo: "acme/app", SHA: sha("d"), At: at(5)})
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", State: deliverymodel.PRMerged, MergeSHA: sha("d"), HeadSHA: sha("b")}}
		}, ""},
		{"open pull request with a newer head", func(f *CloseFacts) {
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", State: deliverymodel.PROpen, HeadSHA: sha("e")}}
		}, "eeeeeeee " + noOK + " | pull request #0 of acme/app is not merged"},
		{"open pull request with its ok", func(f *CloseFacts) {
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 12, State: deliverymodel.PROpen, HeadSHA: sha("b")}}
		}, "pull request #12 of acme/app is not merged"},
		{"open pull request with its ok, by hand and into another branch", func(f *CloseFacts) {
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 12, State: deliverymodel.PROpen, Branch: "try", Base: "next", HeadSHA: sha("b")}}
		}, "pull request #12 of acme/app is not merged"},
		{"no code, taken back and returned by the merge", func(f *CloseFacts) {
			f.Delivery = nil
			f.Task.StatusHistory = []taskmodel.StatusChange{
				{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedAt: at(8), ChangedBy: deliverymodel.AutoMergeActor},
				{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: at(9), ChangedBy: deliverymodel.AutoMergeActor},
			}
		}, ""},
		{"no code, taken back by a person and returned by the merge", func(f *CloseFacts) {
			f.Delivery = nil
			f.Task.StatusHistory = []taskmodel.StatusChange{
				{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedAt: at(8), ChangedBy: "alice"},
				{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: at(9), ChangedBy: deliverymodel.AutoMergeActor},
			}
		}, "handed over again"},
		{"pull request closed without a merge", func(f *CloseFacts) {
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 12, State: deliverymodel.PRClosed, HeadSHA: sha("e")}}
		}, ""},
		{"no code at all", func(f *CloseFacts) { f.Delivery, f.Verdicts[0].SHA = nil, "" }, ""},
		{"no code, handed over again after the ok", func(f *CloseFacts) { f.Delivery, f.HandOver = nil, handOver(9) }, "handed over again"},
		{"GitHub silent, the ok names a reported commit", func(f *CloseFacts) { f.Delivery, f.HandOver = nil, handOver(2, "BBBBBBBB") }, ""},
		{"no code, moved to review again after the ok", func(f *CloseFacts) {
			f.Delivery = nil
			f.Task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: at(9)}, {To: taskmodel.StatusInProgress, ChangedAt: at(10)}}
		}, "handed over again"},
		{"an accepted commit handed over again", func(f *CloseFacts) { f.HandOver = handOver(9, "bbbbbbb") }, ""},
		{"rework GitHub did not tell about", func(f *CloseFacts) { f.HandOver = handOver(2, "bbbbbbb", "ccccccc") }, "that GitHub did not tell about"},
		{"that rework accepted", func(f *CloseFacts) {
			f.HandOver = handOver(4, "ccccccc")
			f.Verdicts = append(f.Verdicts, Verdict{SHA: sha("c"), OK: true, At: at(5)})
		}, ""},
		{"accepted, handed over again with work GitHub did not tell about", func(f *CloseFacts) {
			f.HandOver = handOver(9, "ccccccc")
			f.Verdicts = append(f.Verdicts, Verdict{SHA: sha("c"), OK: true, At: at(5)})
		}, "since the last hand-over"},
		{"an old ok of one reported commit, a new ok of nothing", func(f *CloseFacts) {
			f.Delivery, f.HandOver = nil, handOver(5, "bbbbbbb", "ddddddd")
			f.Verdicts = append(f.Verdicts, Verdict{OK: true, At: at(6)})
		}, "since the last hand-over"},
		{"an old ok of one reported commit, a new ok of another repo", func(f *CloseFacts) {
			f.HandOver = handOver(5, "ccccccc", "ddddddd")
			f.Verdicts = append([]Verdict{{SHA: sha("c"), OK: true, At: at(2)}}, Verdict{SHA: sha("b"), OK: true, At: at(6)})
		}, "since the last hand-over"},
		{"came to review again without naming a commit", func(f *CloseFacts) {
			f.HandOver = handOver(9)
			f.Task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: at(9)}}
		}, "handed over again"},
		{"came to review again, the commits named before the ok", func(f *CloseFacts) {
			f.HandOver = handOver(1, "bbbbbbb")
			f.Task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: at(9)}}
		}, "handed over again"},
		{"came to review again with the accepted commit", func(f *CloseFacts) {
			f.HandOver = handOver(8, "bbbbbbb")
			f.Task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: at(9)}}
		}, ""},
		{"a later report that only answers a scenario", func(f *CloseFacts) {
			f.HandOver = handOver(9)
			f.Task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: at(2)}}
		}, ""},
		{"older commit pushed after the newest", func(f *CloseFacts) {
			f.Delivery.Commits = append(f.Delivery.Commits, deliverymodel.Commit{Repo: "acme/app", SHA: sha("e"), At: at(1)})
		}, "eeeeeeee " + noOK},
		{"the report names the head of a merged pull request", func(f *CloseFacts) {
			f.HandOver = handOver(9, "fffffff")
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", State: deliverymodel.PRMerged, MergeSHA: sha("b"), HeadSHA: sha("f")}}
		}, ""},
		{"the report names a merge that is only on the pull request", func(f *CloseFacts) {
			f.HandOver = handOver(9, "9999999")
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", State: deliverymodel.PRMerged, MergeSHA: sha("9"), HeadSHA: sha("b")}}
		}, ""},
		{"ok, back, then an ok that names no commit", func(f *CloseFacts) {
			f.Verdicts = append(f.Verdicts, Verdict{SHA: sha("b"), At: at(4)}, Verdict{OK: true, At: at(5)})
		}, noOK},
		{"a back that names no commit, then an ok that names none", func(f *CloseFacts) {
			f.Verdicts = append(f.Verdicts, Verdict{At: at(4)}, Verdict{OK: true, At: at(5)})
		}, noOK},
		{"the system's offer to split", func(f *CloseFacts) {
			f.Task.Questions = []taskmodel.Question{{ID: "Q1", Ref: taskmodel.SplitRefPrefix + "1"}}
		}, ""},
		{"prod failed by the machine, whatever the agent says", func(f *CloseFacts) {
			scenario("prod", "pass")(f)
			f.Task.Scenarios[0].Text = "@prod\nScenario: up\nThen GET https://example.com/\nAnd expect status 200"
			f.Task.ProdChecks = []taskmodel.ProdCheck{{ScenarioID: "S1", URL: "https://example.com/", At: at(9)}}
		}, noAnswer},
		{"GitHub silent, the ok names another commit", func(f *CloseFacts) { f.Delivery, f.HandOver = nil, handOver(2, "ccccccc") }, "since the last hand-over names a commit"},
		{"open question", func(f *CloseFacts) { f.Task.Questions = []taskmodel.Question{{ID: "Q1"}} }, "question to the owner is open"},
		{"manual not answered", scenario("manual", ""), noAnswer},
		{"manual not run", scenario("manual", "not_run"), noAnswer},
		{"prod failed", scenario("prod", "fail"), noAnswer},
		{"manual answered", scenario("manual", "pass"), ""},
		{"test not answered: the reviewer's to judge", scenario("test", ""), ""},
		{"manual accepted by the owner", judged("manual", "", taskmodel.VerdictAccepted), ""},
		{"rejected by the owner", judged("test", "pass", taskmodel.VerdictRejected), "owner rejected scenario S1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := closable()
			c.change(f)
			why := NotClosable(f)
			if c.why == "" {
				assert.Empty(t, why)
				return
			}
			parts := strings.Split(c.why, " | ")
			if assert.Len(t, why, len(parts)) {
				for i := range parts {
					assert.Contains(t, why[i], parts[i])
				}
			}
		})
	}
}
