package demo

import (
	"time"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

// addHome seeds "Home renovation", a sequential project: only its first open
// task is available, the rest wait their turn.
func (b *builder) addHome() {
	p := b.project(&projectmodel.Project{
		Name: "Home renovation", Key: "HOME", Area: "Home", Type: projectmodel.TypeSequential,
		Description: "Redo the kitchen and the hallway this winter.",
		Overview:    "Quotes first, then the electrician, then tiles and paint. Nothing starts before the quotes are in.",
	})
	b.task(p, &taskmodel.Task{
		Title:  "Get three quotes for the kitchen",
		Status: taskmodel.StatusInProgress, Priority: taskmodel.PriorityHigh, DueAt: b.day(5, 12), Tags: tags("phone", "errands"),
		Description: "Ask for the same scope from each: cabinets, worktop, fitting. Compare on one sheet.",
	})
	b.task(p, &taskmodel.Task{
		Title: "Book the electrician", Priority: taskmodel.PriorityHigh, Flagged: true,
		DueAt: b.day(-1, 17), Tags: tags("phone"), // overdue: shows in the Due view
	})
	b.task(p, &taskmodel.Task{
		Title: "Pick floor tiles", Flagged: true, Tags: tags("errands/hardware"),
		Description: "Matt, light grey, at least 60x60. Bring a sample home before ordering.",
	})
	b.task(p, &taskmodel.Task{
		Title: "Paint the hallway", Priority: taskmodel.PriorityLow, DeferUntil: b.day(10, 8), DeferReason: "the new wiring goes in first", Tags: tags("home", "energy:low"),
	})
}

// addLife seeds "Life admin", a single-action list: unrelated errands and
// habits, one repeating task, and a done and a cancelled one for contrast.
func (b *builder) addLife() {
	p := b.project(&projectmodel.Project{
		Name: "Life admin", Key: "LIFE", Area: "Home", Type: projectmodel.TypeSingleAction,
		Description: "Errands, calls and habits that belong to no bigger project.",
	})
	b.task(p, &taskmodel.Task{Title: "Call the dentist", DueAt: b.day(0, 17), Tags: tags("phone")})
	b.task(p, &taskmodel.Task{
		Title: "Renew the passport", Priority: taskmodel.PriorityMedium, DueAt: b.day(14, 12), Tags: tags("errands"),
		Description: "Needs a new photo and the old passport. The office takes appointments online.",
	})
	b.task(p, &taskmodel.Task{
		Title: "Water the plants", DueAt: b.day(1, 9), Tags: tags("home", "energy:low"),
		Repeat: &taskmodel.RepeatState{Rule: taskmodel.RepeatRule{Every: 1, Unit: taskmodel.RepeatWeek, From: taskmodel.RepeatFromCompletion}},
	})
	b.task(p, &taskmodel.Task{Title: "Book a table for Saturday", Status: taskmodel.StatusDone, Tags: tags("phone")})
	b.task(p, &taskmodel.Task{Title: "Try the new pasta recipe", Status: taskmodel.StatusSomeday, Tags: tags("home")})
	b.task(p, &taskmodel.Task{
		Title: "Return the old router", Status: taskmodel.StatusCancelled, Tags: tags("errands"),
		CancelReason: "Kept it as a spare.",
	})
}

// addInbox seeds a few unprocessed captures from different places: typed in
// the web UI, sent by a script, by an agent and by a webhook. This is the GTD
// inbox the visitor can process.
func (b *builder) addInbox() {
	b.thought("Look into a standing desk", thoughtmodel.SourceWeb, 90*time.Minute)
	b.thought("Email Sam about the invoice template", thoughtmodel.SourceWeb, 5*time.Hour)
	b.thought("Idea: a weekly review reminder on Fridays", thoughtmodel.SourceAPI, 26*time.Hour)
	b.thought("The contact form has no spam protection (noticed while testing)", thoughtmodel.SourceMCP, 30*time.Hour)
	b.thought("Buy a birthday gift for Mum", thoughtmodel.SourceWeb, 2*24*time.Hour)
}
