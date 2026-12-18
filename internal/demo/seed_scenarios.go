package demo

import (
	"time"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Scenario texts of the showcase task. They are real Gherkin that passes
// taskmodel.ParseScenario (a test checks it), one per validation tag the
// owner meets most: @test, @command, manual and @prod.
const (
	scenarioLinks = "@test\nScenario: Every link on the docs page resolves\n  Given the docs page is built\n  When the link checker runs\n  Then no link answers 404\n  And test: TestDocsLinksResolve"
	scenarioBuild = "@command\nScenario: The build is clean\n  Given a fresh checkout\n  When the site is built\n  Then the build prints no warnings\n  And expect: \"0 warnings\""
	scenarioPhone = "Scenario: The footer links read well on a phone\n  Given the docs page on a 390px wide screen\n  When the footer is open\n  Then the links wrap and stay tappable"
	scenarioTitle = "Scenario: The page title reads well in search results\n  Given the docs page\n  When it shows up in a search\n  Then the title is under 60 characters and says what the page is"
	scenarioProd  = "@prod\nScenario: The docs page is live\n  Given the public docs\n  When GET https://example.com/\n  Then expect status 200\n  And expect body contains \"Example Domain\""
)

// showcaseAgent is the display name of the agent that did the work.
const showcaseAgent = "docs-agent"

// addScenarioTask seeds the task that shows the acceptance flow end to end:
// the owner's scenarios, the agent's report with an answer to each, the
// score iamhero computes from the evidence (not from the agent's confidence),
// the owner's verdicts, a @prod scenario with the check iamhero ran itself,
// and a review comment.
func (b *builder) addScenarioTask(p *projectmodel.Project) {
	sc := func(id, text, tag string) taskmodel.Scenario {
		return taskmodel.Scenario{
			ID: id, Text: text, Tag: tag, AuthorID: b.tenant, AuthorName: "you",
			CreatedAt: b.ago(30 * time.Hour), UpdatedAt: b.ago(30 * time.Hour),
		}
	}
	answers := []taskmodel.ScenarioResult{
		{
			ID: "S1", Result: "pass", EvidenceKind: "test", Confidence: 90, ConfidenceSet: true,
			Evidence: "=== RUN   TestDocsLinksResolve\n--- PASS: TestDocsLinksResolve (0.84s)\nPASS",
		},
		{
			ID: "S2", Result: "pass", EvidenceKind: "command", Confidence: 85, ConfidenceSet: true,
			Evidence: "$ make site\nbuild finished in 3.1s, 0 warnings",
		},
		{
			// Reasoning only: the owner rejects it below, because the
			// agent's claim does not hold on a real phone.
			ID: "S3", Result: "pass", EvidenceKind: "reasoning", Confidence: 90, ConfidenceSet: true,
			Evidence: "The footer uses flex-wrap and every link has a 44px hit area, so it wraps and stays tappable.",
		},
		{
			// Also reasoning with high confidence and not judged yet: this
			// is the one the scorecard flags as "claimed, not shown".
			ID: "S5", Result: "pass", EvidenceKind: "reasoning", Confidence: 85, ConfidenceSet: true,
			Evidence: "The title is 41 characters: \"Docs - install and first steps\".",
		},
	}
	t := b.task(p, &taskmodel.Task{
		Title:       "Fix broken links on the docs page",
		Description: "Three links on the docs page answer 404 after the last restructuring. Fix them and make sure the check runs in CI so it cannot come back.",
		Status:      taskmodel.StatusReview, Type: taskmodel.TypeBug, Priority: taskmodel.PriorityHigh, Tags: tags("desk"),
		Scenarios: []taskmodel.Scenario{
			sc("S1", scenarioLinks, "test"), sc("S2", scenarioBuild, "command"),
			sc("S3", scenarioPhone, "manual"), sc("S4", scenarioProd, "prod"), sc("S5", scenarioTitle, "manual"),
		},
		ScenarioSeq: 5,
		LastAnswers: answers, LastAnswersBy: showcaseAgent,
		Verdicts: []taskmodel.ScenarioVerdict{
			{
				ID: "S1", Verdict: taskmodel.VerdictAccepted, Note: "Matches what CI showed.", Claimed: "pass/test",
				Agent: showcaseAgent, Confidence: 90, ConfidenceSet: true, By: "you", ByID: b.tenant, At: b.ago(40 * time.Minute),
			},
			{
				ID: "S3", Verdict: taskmodel.VerdictRejected, Note: "On my phone the last link is still cut off.", Claimed: "pass/reasoning",
				Agent: showcaseAgent, Confidence: 90, ConfidenceSet: true, By: "you", ByID: b.tenant, At: b.ago(35 * time.Minute),
			},
		},
		ProdChecks: []taskmodel.ProdCheck{b.prodCheck()},
	})

	report := &taskmodel.Report{
		State:   taskmodel.ReportReadyForReview,
		Summary: "Fixed the three 404 links, added the link checker to CI and rebuilt the docs.",
		Done:    []string{"Corrected the three dead links", "Added TestDocsLinksResolve and ran it in CI", "Rebuilt the site without warnings"},
		Verified: []string{
			"TestDocsLinksResolve passes (0.84s)", "make site prints 0 warnings",
		},
		Left:          []string{"Check the footer on a real phone"},
		Risks:         []string{"The link checker needs network access in CI"},
		Commits:       []taskmodel.CommitRef{{SHA: "3f9c2ab", Title: "docs: fix dead links and check them in CI", URL: "https://github.com/example/site/commit/3f9c2ab"}},
		ProgressDone:  3,
		ProgressTotal: 4,
		Scenarios:     answers,
	}
	b.comment(t, &taskmodel.Comment{
		AuthorType: "agent", AuthorID: "demo-agent-docs", AuthorName: showcaseAgent, Type: taskmodel.CommentReport,
		Body: report.Markdown(), Report: report, CreatedAt: b.ago(50 * time.Minute),
	})
	review := &taskmodel.Review{
		Verdict: taskmodel.ReviewOK,
		Summary: "The fix is right and the check is a good guard. One nit, nothing blocking.",
		Points:  []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityNit, Where: "docs/index.md", What: "one external link redirects twice", Fix: "link to the final address"}},
		Checked: []string{"read the diff", "ran the link checker locally"}, NotChecked: []string{"the footer on a real phone"},
	}
	b.comment(t, &taskmodel.Comment{
		AuthorType: "agent", AuthorID: "demo-agent-review", AuthorName: "review-agent", Type: taskmodel.CommentReview,
		Body: review.Markdown(), Review: review, CreatedAt: b.ago(45 * time.Minute),
	})
	b.comment(t, &taskmodel.Comment{
		Body:      "Rejected S3: the footer is still cut off on a 390px screen. The rest looks fine.",
		CreatedAt: b.ago(30 * time.Minute),
	})
}

// prodCheck is the stored result of the @prod scenario S4: the check iamhero
// ran itself, with a short history (one failed run a few hours ago) so the
// "last runs" strip has something to show. The check is stored, not run: the
// demo plan allows only a few real runs a day.
func (b *builder) prodCheck() taskmodel.ProdCheck {
	var runs []taskmodel.ProdRun
	for i := 5; i >= 0; i-- {
		r := taskmodel.ProdRun{Pass: true, Status: 200, At: b.ago(time.Duration(i) * time.Hour)}
		if i == 3 {
			r.Pass, r.Status = false, 503
		}
		runs = append(runs, r)
	}
	return taskmodel.ProdCheck{
		ScenarioID: "S4", URL: "https://example.com/", Pass: true, Status: 200,
		Excerpt: "<!doctype html><html><head><title>Example Domain</title>", At: b.ago(10 * time.Minute),
		DurationMs: 143, Bytes: 1256, ContentType: "text/html; charset=UTF-8", History: runs,
	}
}
