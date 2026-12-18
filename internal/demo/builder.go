package demo

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/mg"
)

// builder collects the sample documents in memory and writes them with one
// insert per collection. Keeping the seed as plain model structs (instead of
// calling the services) means the seed needs no wiring and cannot be refused
// by the demo plan's own limits.
type builder struct {
	now    time.Time
	tenant string

	projects []any
	tasks    []any
	comments []any
	thoughts []any
	counters []any
	// numbers is the last task number handed out per project.
	numbers map[bson.ObjectID]int64
}

func newBuilder(now time.Time, tenant string) *builder {
	return &builder{now: now, tenant: tenant, numbers: map[bson.ObjectID]int64{}}
}

// ago and in give moments relative to the seed time, so "due tomorrow" is
// tomorrow whenever the demo is reset.
func (b *builder) ago(d time.Duration) time.Time { return b.now.Add(-d) }

// day is midnight UTC n days from today (negative = past), plus hour.
func (b *builder) day(n, hour int) *time.Time {
	t := b.now.UTC().Truncate(24*time.Hour).AddDate(0, 0, n).Add(time.Duration(hour) * time.Hour)
	return &t
}

// project adds a project. Name, Key and Area are the caller's; the rest is
// filled in here.
func (b *builder) project(p *projectmodel.Project) *projectmodel.Project {
	p.ID = bson.NewObjectID()
	p.TenantID = b.tenant
	p.CreatedAt, p.UpdatedAt = b.ago(14*24*time.Hour), b.ago(2*time.Hour)
	if p.Status == "" {
		p.Status = projectmodel.StatusActive
	}
	b.projects = append(b.projects, p)
	return p
}

// task adds a task to p with the next key (KEY-n) and the usual defaults.
// A status other than todo gets a status history entry, so the Activity tab
// has something to show.
func (b *builder) task(p *projectmodel.Project, t *taskmodel.Task) *taskmodel.Task {
	b.numbers[p.ID]++
	t.ID = bson.NewObjectID()
	t.TenantID, t.ProjectID = b.tenant, p.ID
	t.Number = b.numbers[p.ID]
	t.Key = fmt.Sprintf("%s-%d", p.Key, t.Number)
	if t.Status == "" {
		t.Status = taskmodel.StatusTodo
	}
	if t.Type == "" {
		t.Type = taskmodel.TypeChore
	}
	if t.Priority == "" {
		t.Priority = taskmodel.PriorityMedium
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = b.ago(7 * 24 * time.Hour)
	}
	t.UpdatedAt = b.ago(time.Hour)
	if t.Status != taskmodel.StatusTodo {
		at := b.ago(26 * time.Hour)
		t.StatusHistory = append(t.StatusHistory, taskmodel.StatusChange{
			From: taskmodel.StatusTodo, To: t.Status, ChangedBy: b.tenant, ActorType: "user", ChangedAt: at,
		})
		t.LastStatusChangeAt = &at
	}
	if t.Status == taskmodel.StatusDone {
		done := b.ago(20 * time.Hour)
		t.CompletedAt = &done
	}
	b.tasks = append(b.tasks, t)
	return t
}

// subtask adds a task under parent, in the parent's project.
func (b *builder) subtask(p *projectmodel.Project, parent *taskmodel.Task, order int, t *taskmodel.Task) {
	id := parent.ID
	t.ParentTaskID = &id
	t.DependencyOrder = order
	b.task(p, t)
}

// comment adds a comment on task t.
func (b *builder) comment(t *taskmodel.Task, c *taskmodel.Comment) {
	c.ID = bson.NewObjectID()
	c.TenantID, c.TaskID = b.tenant, t.ID
	if c.AuthorType == "" {
		c.AuthorType, c.AuthorID = "user", b.tenant
	}
	if c.UpdatedAt.IsZero() {
		c.UpdatedAt = c.CreatedAt
	}
	b.comments = append(b.comments, c)
}

// thought adds an inbox item (an unprocessed thought without a project).
func (b *builder) thought(content string, src thoughtmodel.ThoughtSource, age time.Duration) {
	at := b.ago(age)
	b.thoughts = append(b.thoughts, &thoughtmodel.Thought{
		ID: bson.NewObjectID(), TenantID: b.tenant, Content: content,
		Status: thoughtmodel.StatusRaw, Source: src, CreatedAt: at, UpdatedAt: at,
	})
}

// write inserts everything and the per-project task counters, so a task the
// visitor creates gets the next number instead of colliding with a seeded key.
func (b *builder) write(ctx context.Context, ses *mg.Session) error {
	for id, n := range b.numbers {
		b.counters = append(b.counters, bson.D{
			{Key: "tenantID", Value: b.tenant}, {Key: "projectID", Value: id}, {Key: "counter", Value: n},
		})
	}
	for _, c := range []struct {
		name string
		docs []any
	}{
		{"projects", b.projects}, {"tasks", b.tasks}, {"task_counters", b.counters},
		{"task_comments", b.comments}, {"thoughts", b.thoughts},
	} {
		if len(c.docs) == 0 {
			continue
		}
		if _, err := ses.Collection(c.name).InsertMany(ctx, c.docs); err != nil {
			return fmt.Errorf("insert %s: %w", c.name, err)
		}
	}
	return nil
}

// tags builds a tag list from "key" / "key:value" strings. The seed's tags
// are constants, so a bad one is a programming error caught by the tests.
func tags(raw ...string) []taskmodel.TagPair {
	out := make([]taskmodel.TagPair, 0, len(raw))
	for _, r := range raw {
		p, err := taskmodel.ParseTagRef(r)
		if err != nil {
			panic("demo seed: bad tag " + r + ": " + err.Error())
		}
		out = append(out, p)
	}
	return out
}
