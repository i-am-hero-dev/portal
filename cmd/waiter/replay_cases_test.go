package main

import (
	"fmt"
	"time"

	"iamhero.dev/pkg/temporaltest"
)

// historyCases are the recorded runs. A case whose file exists is not recorded
// again, it says what the file shows. All data is invented: the files go to the
// public repo.
func historyCases() []temporaltest.Case {
	return slicesOf(waitingCases(), signalledCases(), stepCases(), scheduledCases(), lookAgainCases(), startWaitsCases(), soonCases(), publishCases(), scanCases(), epicQACases())
}

func slicesOf(all ...[]temporaltest.Case) []temporaltest.Case {
	var out []temporaltest.Case
	for _, cases := range all {
		out = append(out, cases...)
	}
	return out
}

type (
	answers = map[string][]temporaltest.Answer
	steps   = []temporaltest.Step
)

const (
	exampleID = "64b000000000000000000001"
	record    = `{"tenantID":"acme","id":"` + exampleID + `"}`
	pull      = `{"tenantID":"acme","taskID":"` + exampleID + `","repo":"acme/shop","pr":7,"sha":"c0ffee"}`
	handOver  = `{"tenantID":"acme","taskID":"` + exampleID + `","gen":"g1"}`
	prOfTwo   = `{"tenantID":"acme","projectID":"` + exampleID + `","projectKey":"DEMO","pr":{"Repo":"acme/shop","Number":7,"State":"open","Branch":"hero/DEMO-2","HeadSHA":"c0ffee"}}`
	failedJob = `{"tenantID":"acme","projectID":"` + exampleID + `","repo":"acme/shop","job":7,"sha":"c0ffee","name":"tests","at":"2026-01-02T03:04:05Z"}`
	uploadFor = `{"TenantID":"acme","LinkID":"` + exampleID + `","Deadline":"%s"}`
)

func gives(json ...string) []temporaltest.Answer {
	out := make([]temporaltest.Answer, len(json))
	for i, j := range json {
		out[i].JSON = j
	}
	return out
}

func fails(why string) []temporaltest.Answer { return []temporaltest.Answer{{Fails: why}} }

func signal(name, value string) temporaltest.Step {
	return temporaltest.Step{Signal: name, Value: value}
}

func pass(d time.Duration) temporaltest.Step { return temporaltest.Step{Wait: d} }

// signalledCases take a signal while a step runs, and start over.
func signalledCases() []temporaltest.Case {
	plan := `{"tenantID":"acme","taskID":"` + exampleID + `","person":"alice"}`
	planAgain, again := signal("plan-again", plan), signal("again", "")
	during := func(s *temporaltest.Step) []temporaltest.Answer { return []temporaltest.Answer{{Signal: s}} }
	return []temporaltest.Case{
		{Workflow: "reaction.plan", Name: "asked-again", Input: plan, Answers: answers{"reaction.plan_activity": during(&planAgain)}},
		{Workflow: "reaction.plan", Name: "not-planned", Input: plan, Answers: answers{"reaction.plan_activity": fails("the commit is not pushed")}},
		{Workflow: "reaction.plan", Name: "tried-again", Input: plan, Answers: answers{"reaction.plan_activity": append(fails("the commit is not pushed"), gives(`false`)...), "reaction.plan_failed": gives(`true`)}, Steps: steps{planAgain}},
		{Workflow: "pace.count", Name: "asked-again", Input: `{"tenantID":"acme"}`, Answers: answers{"pace.count_projects": during(&again)}},
		{Workflow: "release.read", Name: "asked-again", Input: `"acme/shop"`, Answers: answers{"release.read_branch": during(&again)}},
		{Workflow: "repofile.sync", Name: "asked-again", Input: `{"tenantID":"acme","taskID":"` + exampleID + `"}`, Answers: answers{"repofile.read_and_store": during(&again)}},
		{Workflow: "tierrefresh.repo", Name: "asked-again", Input: `"acme/shop"`, Answers: answers{"tierrefresh.read_and_store": during(&again)}},
	}
}

// stepCases have several steps and no wait of their own.
func stepCases() []temporaltest.Case {
	delivery := `{"TenantID":"acme","SubscriptionID":"` + exampleID + `","EventType":"task.updated","DeliveryID":"d1"}`
	copyPage := `{"TenantID":"acme","Actor":{},"Source":"` + exampleID + `","Target":"` + exampleID + `","Version":2}`
	word := `{"tenantID":"acme","name":"garden","model":"example-embedder"}`
	texts := `{"names":["garden","yard"],"texts":["garden: plants","yard: outside"],"descs":["plants","outside"]}`
	page := make([]byte, 0, 8192)
	for i := range 50 { // a full page, so a second one is read
		if i > 0 {
			page = append(page, ',')
		}
		page = fmt.Appendf(page, `{"id":"64b0000000000000000001%02d","tenantID":"acme","name":"word%d"}`, i, i)
	}
	items := `[{"tenantID":"acme","id":"1","content":"buy paint"},{"tenantID":"acme","id":"2","content":"call Bob"}]`
	embed := `{"tenantID":"acme","model":"example-embedder","items":[{"taskID":"` + exampleID + `","hash":"h1","text":"Paint the fence"}]}`
	many, two := make([]byte, 0, 2048), `[`+embed+`,{"tenantID":"globex","model":"example-embedder","items":[]}]`
	for i := range 17 { // two batches
		if i > 0 {
			many = append(many, ',')
		}
		many = fmt.Appendf(many, `{"taskID":"64b0000000000000000002%02d","hash":"h%d","text":"task %d"}`, i, i, i)
	}
	instruction := `{"ID":"` + exampleID + `","TenantID":"acme","Instruction":"ask who is free"}`
	planned := `{"Reply":"Sent to two sessions.","Sent":[{"SessionID":"s1","Text":"are you free?"},{"SessionID":"s2","Text":"are you free?"}]}`
	questions := `{"TenantID":"acme","TaskID":"` + exampleID + `","QuestionIDs":["q1","q2"]}`
	sorted := `{"state":"agent","decision":"obvious","reason":"one right answer","at":"2026-01-02T03:04:05Z"}`
	install := `{"ID":"i1","Tenant":"acme","Person":"alice","InstallationID":1}`
	return []temporaltest.Case{
		{Workflow: "webhook.deliver_stored", Name: "delivered", Input: delivery},
		{Workflow: "webhook.deliver_stored", Name: "failed", Input: delivery, Answers: answers{"webhook.attempt_stored": fails("status 500")}},
		{Workflow: "webhook.deliver", Name: "delivered", Input: delivery},
		{Workflow: "page.publish_copy", Name: "copied", Input: copyPage},
		{
			Workflow: "contextreview.review", Name: "meaning-then-review", Input: word,
			Answers: answers{
				"contextreview.meaning_texts": gives(texts),
				"embedding.embed":             {{Fails: "no GPU"}, {JSON: `[[0.1,0.2],[0.3,0.4]]`}},
				"contextreview.meaning_check": gives("false"),
			},
		},
		{Workflow: "contextreview.review", Name: "without-a-model", Input: `{"tenantID":"acme","name":"garden"}`},
		{
			Workflow: "contextreview.sweep", Name: "two-pages", Input: `"example-embedder"`,
			Answers: answers{"contextreview.unchecked_page": gives("["+string(page)+"]", "[]")},
		},
		{
			Workflow: "contextreview.sweep", Name: "before-pages", Input: `"example-embedder"`, Before: []string{"page-unchecked-contexts"},
			Answers: answers{"contextreview.unchecked": gives(`[{"tenantID":"acme","name":"attic"},{"tenantID":"acme","name":"cellar"}]`)},
		},
		{
			Workflow: "embedding.embed_tasks", Name: "on-the-cpu", Input: embed,
			Answers: answers{"embedding.embed": {{Fails: "no GPU"}, {JSON: `[[0.1,0.2]]`}}},
		},
		{Workflow: "embedding.embed_tasks", Name: "two-batches", Input: `{"tenantID":"acme","model":"example-embedder","items":[` + string(many) + `]}`},
		{Workflow: "embedding.sweep", Name: "two-tenants", Answers: answers{"embedding.find_stale": gives(two)}},
		{
			Workflow: "embedding.semantic_search", Name: "ranked", Input: `{"tenantID":"acme","model":"example-embedder","query":"fence","key":"k1"}`,
			Answers: answers{"embedding.embed": gives(`[[0.1,0.2]]`)},
		},
		{Workflow: "inboxtriage.sweep", Name: "two-items", Answers: answers{"inboxtriage.pending": gives(items)}},
		{Workflow: "dispatch.sessions", Name: "two-messages", Input: instruction, Answers: answers{"dispatch.plan": gives(planned)}},
		{Workflow: "dispatch.sessions", Name: "not-planned", Input: instruction, Answers: answers{"dispatch.plan": fails("no model")}},
		{
			Workflow: "QuestionTriage", Name: "two-questions", Input: questions,
			Answers: answers{"QuestionTriageDecide": gives(sorted, sorted), "QuestionTriageSettle": gives("true", "true")},
		},
		{Workflow: "tierpredict.predict", Name: "predicted", Input: handOver},
		{Workflow: "tierpredict.predict", Name: "no-model", Input: handOver, Answers: answers{"tierpredict.run": fails("no model")}},
		{Workflow: "prcommits.record", Name: "read", Input: `{"tenantID":"acme","taskID":"` + exampleID + `","repo":"acme/app","pr":3}`},
		{Workflow: "prci.record", Name: "read-twice", Input: `{"tenantID":"acme","taskID":"` + exampleID + `","repo":"acme/app","sha":"c0ffee"}`},
		{Workflow: "prtasks.tie", Name: "read", Input: prOfTwo},
		{Workflow: "prtasks.tie", Name: "list-is-behind", Input: prOfTwo, Answers: answers{"prtasks.read_and_tie": gives("true", "false")}, Steps: steps{pass(6 * time.Second)}},
		{Workflow: "prheads.record", Name: "read-twice", Input: `{"tenantID":"acme","taskID":"` + exampleID + `","repo":"acme/app"}`},
		{
			Workflow: "prheads.record", Name: "gave-up", Input: `{"tenantID":"acme","taskID":"` + exampleID + `","repo":"acme/app"}`,
			Answers: answers{"prheads.read_and_record": fails("no answer")},
		},
		{Workflow: "repofile.sync", Name: "read", Input: `{"tenantID":"acme","taskID":"` + exampleID + `"}`},
		{
			Workflow: "repofile.sync", Name: "gave-up", Input: `{"tenantID":"acme","taskID":"` + exampleID + `"}`,
			Answers: answers{"repofile.read_and_store": fails("no answer")},
		},
		{Workflow: "release.read_log", Name: "read", Input: failedJob},
		{Workflow: "release.read_log", Name: "gave-up", Input: failedJob, Answers: answers{"release.read_job_log": fails("no answer")}},
		{Workflow: "tier-labels", Name: "labelled", Input: `{"tenantID":"acme","taskID":"` + exampleID + `"}`},
		{Workflow: "tier-labels-sweep", Name: "done"},
		{Workflow: "tierdiff.record", Name: "recorded", Input: handOver},
		{Workflow: "tierdiff.record", Name: "unreadable", Input: handOver, Answers: answers{"tierdiff.read_and_record": fails("no access")}},
		{Workflow: "TaskReview", Name: "reviewed", Input: `{"TenantID":"acme","TaskID":"` + exampleID + `","Gen":"g1"}`},
		{
			Workflow: "TaskReview", Name: "no-model", Input: `{"TenantID":"acme","TaskID":"` + exampleID + `","Gen":"g1"}`,
			Answers: answers{"TaskReviewRun": fails("no model")},
		},
		{
			Workflow: "tenants.leave", Name: "cleaned-twice", Input: `{"tenantID":"acme","userID":"u1"}`,
			Steps: steps{pass(62 * time.Second)},
		},
		{Workflow: "signupnotice.notify", Name: "told", Input: `{"userID":"u1","email":"alice@example.com","displayName":"alice"}`},
		{Workflow: "github.install.verify", Name: "verified", Input: install},
		{Workflow: "github.install.verify", Name: "failed", Input: install, Answers: answers{"github.install.verify.activity": fails("bad code")}},
		{Workflow: "push.test", Name: "sent", Input: `{"TenantID":"acme","UserID":"u1","Key":"k1"}`, Answers: answers{"push.test_send": gives(`{"sent":1}`)}},
	}
}

// scheduledCases are the workflows of one step.
func scheduledCases() []temporaltest.Case {
	inputs := map[string]string{
		"QuestionTriageSweep":             "",
		"TaskReviewDigest":                "",
		"TaskReviewRecheck":               "",
		"admin.temporal_health":           "",
		"agent.stale-detection":           "",
		"reaction.plan_sweep":             "",
		"automerge.sweep":                 `{"tenantID":"acme","projectID":"` + exampleID + `","repo":"acme/app"}`,
		"agentevent.transcript.clean":     `{"tenantID":"acme","sessionID":"s1","version":"v1"}`,
		"agentevent.watchdog":             "",
		"assignnotify.push":               `{"kind":"assigned","assigneeID":"u1","tenantID":"acme","taskKey":"DEMO-1","title":"Paint the fence"}`,
		"assistant.refresh_prd_skill":     "",
		"auth.magic_link_email":           `"mail-1"`,
		"demo.reset":                      "",
		"embedding.relate_refresh":        "",
		"limitwarn.sweep":                 "",
		"rulescheck.expire":               "",
		"tenants.leave_sweep":             "",
		"objects.delete":                  `"pages/example.html"`,
		"orchestrator.logs":               "",
		"orchestrator.release_waits":      "",
		"orchestrator.sweep":              "",
		"pace.daily":                      "",
		"prci.sweep":                      "",
		"redis.memory_alarm":              "",
		"epicqa.sweep":                    "",
		"epicqa.scan":                     "",
		"release.hourly":                  "",
		"reminder.fire":                   `{"tenantID":"acme","reminderID":"` + exampleID + `"}`,
		"runner.github_operation":         `{"ID":"op1","Kind":"access","Repo":"acme/shop","TenantID":"acme","RunnerName":"laptop"}`,
		"runner.refresh_release_manifest": "",
		"runner.week_counts":              "",
		"secscan.sweep":                   "",
		"spend.estimates":                 "",
		"spend.hours":                     "",
		"task.prod_checks":                `{"tenantID":"acme","taskID":"` + exampleID + `"}`,
		"tierpredict.settle":              "",
		"tierpredict.sweep":               "",
		"tierrefresh.daily":               "",
	}
	out := make([]temporaltest.Case, 0, len(inputs))
	for name, input := range inputs {
		out = append(out, temporaltest.Case{Workflow: name, Name: "done", Input: input})
	}
	return out
}
