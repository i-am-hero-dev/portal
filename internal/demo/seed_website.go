package demo

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// addWebsite seeds the "Website launch" project: a work project with a task
// an agent is working on right now, a deferred and a dependent task, subtasks
// and the one task that shows the whole acceptance-scenario flow (see
// addScenarioTask).
func (b *builder) addWebsite() {
	p := b.project(&projectmodel.Project{
		Name: "Website launch", Key: "SITE", Area: "Work", Type: projectmodel.TypeParallel,
		Description: "Ship the public site for a small product: pricing, docs, analytics and a launch announcement.",
		Overview: "**Where it stands**\n\n- Pricing copy is being written (an agent has the task).\n" +
			"- Docs link check is in review, see the scenarios on the task.\n- Analytics waits for the domain.\n",
	})

	pricing := b.task(p, &taskmodel.Task{
		Title:       "Write the pricing page copy",
		Description: "Three plans, one sentence each, a comparison table and an FAQ of five questions.\n\n**Done when** the copy is in the repo and the owner has read it once.",
		Status:      taskmodel.StatusInProgress, Type: taskmodel.TypeDocs, Priority: taskmodel.PriorityHigh,
		Flagged: true, DueAt: b.day(2, 17), Tags: tags("desk", "energy:high"),
		Claim: &taskmodel.Claim{
			ActorID: "demo-agent-writer", ActorType: "agent", ActorName: "writer-agent", OwnerID: b.tenant,
			TTLSeconds: 3600, ClaimedAt: b.ago(20 * time.Minute), ExpiresAt: b.now.Add(40 * time.Minute),
			Beats: []time.Time{b.ago(20 * time.Minute), b.ago(15 * time.Minute), b.ago(10 * time.Minute), b.ago(5 * time.Minute)},
		},
	})
	b.subtask(p, pricing, 0, &taskmodel.Task{Title: "Draft three plan names", Status: taskmodel.StatusDone, Priority: taskmodel.PriorityLow})
	b.subtask(p, pricing, 1, &taskmodel.Task{Title: "Write the FAQ answers", Priority: taskmodel.PriorityMedium})
	b.subtask(p, pricing, 2, &taskmodel.Task{Title: "Proofread the comparison table", Priority: taskmodel.PriorityLow})
	b.comment(pricing, &taskmodel.Comment{
		AuthorType: "agent", AuthorID: "demo-agent-writer", AuthorName: "writer-agent", Type: taskmodel.CommentProgress,
		Body: "Plan names are agreed and the comparison table is drafted. Starting on the FAQ.", CreatedAt: b.ago(12 * time.Minute),
	})
	b.comment(pricing, &taskmodel.Comment{
		Body: "Keep it plain: no superlatives, and say what the free plan really limits.", CreatedAt: b.ago(3 * time.Hour),
	})

	analytics := b.task(p, &taskmodel.Task{
		Title:       "Set up privacy-friendly analytics",
		Description: "Pick a cookie-less tool and add the snippet to the layout. Waits until the domain points at the host.",
		Type:        taskmodel.TypeChore, DeferUntil: b.day(3, 9), Tags: tags("desk"),
	})
	b.task(p, &taskmodel.Task{
		Title: "Check the first week of traffic", Type: taskmodel.TypeResearch, Priority: taskmodel.PriorityLow,
		DependsOn: []bson.ObjectID{analytics.ID}, Tags: tags("desk", "energy:low"),
	})
	b.task(p, &taskmodel.Task{
		Title: "Choose a hosting provider", Status: taskmodel.StatusDone, Type: taskmodel.TypeResearch,
		Description: "Compared three providers on price, region and deploy time. Picked the cheapest with a European region.",
	})
	b.task(p, &taskmodel.Task{
		Title: "Plan the launch announcement", Status: taskmodel.StatusSomeday, Type: taskmodel.TypeDocs,
		Description: "A post and one email. Not committed to until the pricing copy is done.",
	})
	b.task(p, &taskmodel.Task{
		Title: "Add spam protection to the contact form", Type: taskmodel.TypeFeature, Priority: taskmodel.PriorityMedium,
		Source: &taskmodel.Source{Kind: taskmodel.SourceKindChat, Title: "Found by an agent while testing the form", Note: "It came in through the inbox."},
	})
	b.addScenarioTask(p)
}
