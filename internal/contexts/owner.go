package contexts

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// The owner's edits on the /contexts page (HERO-319 step 5). Agents only
// create and merge through MCP; the owner can also rewrite a description
// and delete a context nothing uses.

// List returns every context of the caller's tenant, by name.
func (s *Service) List(ctx context.Context) ([]Context, error) { return s.store.List(ctx) }

// Redescribe replaces the description of an existing context. It is checked
// for duplicates like a new one (against the other contexts), so the owner
// cannot describe two contexts as the same thing either.
func (s *Service) Redescribe(ctx context.Context, name, description string) (*Context, error) {
	if err := denyScoped(ctx); err != nil {
		return nil, err
	}
	c, err := s.store.Find(ctx, name)
	if err != nil {
		return nil, err
	}
	description = strings.TrimSpace(description)
	if n := len([]rune(description)); n < 10 || n > 500 {
		return nil, errx.Validation("description must be 10 to 500 characters: say where or with what tasks with this context can be done")
	}
	if err = s.check(ctx, c, description); err != nil {
		return nil, err
	}
	if err = s.store.Describe(ctx, c); err != nil {
		return nil, err
	}
	s.changed(ctx)
	if s.onCreated != nil { // the new text is checked by meaning too
		s.onCreated(ctx, tenant.MustGet(ctx), c.Name)
	}
	return c, nil
}

// check sets the description of c and refuses one whose words nearly copy
// another context (wordDuplicates). The vector is dropped and c marked
// unchecked: the background check embeds it and looks for contexts with
// the same meaning (contextreview), never this request.
func (s *Service) check(ctx context.Context, c *Context, description string) error {
	c.Description, c.Model, c.Vector, c.Unchecked = description, "", nil, true
	all, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	if near := wordDuplicates(all, c.Name, description); len(near) > 0 {
		return errx.Validation("context " + c.Name + " overlaps existing contexts, use one of them: " + Format(near, 5))
	}
	return nil
}

// Delete removes a context that no task carries, open or finished. One in
// use is a conflict: merging keeps its tasks findable, deleting would not.
func (s *Service) Delete(ctx context.Context, name string) error {
	if err := denyScoped(ctx); err != nil {
		return err
	}
	if s.tasks == nil {
		return fmt.Errorf("contexts: delete needs the tasks collection (WithTasks)")
	}
	if _, err := s.store.Find(ctx, name); err != nil {
		return err
	}
	plain := bson.D{{Key: "key", Value: name}, {Key: "value", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}}
	n, err := s.tasks.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "tags", Value: bson.D{{Key: "$elemMatch", Value: plain}}}}))
	if err != nil {
		return fmt.Errorf("count tasks of context: %w", err)
	}
	if n > 0 {
		return errx.Conflict("context " + name + " is on " + tasksText(n) + " (finished ones count too): merge it into another instead")
	}
	if _, err = s.rows.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "name", Value: name}})); err != nil {
		return fmt.Errorf("delete context: %w", err)
	}
	s.changed(ctx)
	return nil
}

// tasksText is "1 task" or "N tasks".
func tasksText(n int64) string {
	if n == 1 {
		return "1 task"
	}
	return strconv.FormatInt(n, 10) + " tasks"
}

// Uses counts the tasks of the caller's tenant that carry each context as a
// plain tag, open or finished: the page offers Delete only at zero, the
// same rule Delete enforces (HERO-319 UI review).
func (s *Service) Uses(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	if s.tasks == nil {
		return out, nil
	}
	cur, err := s.tasks.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: mg.MustWithTenant(ctx, areascope.TaskFilter(ctx, bson.D{}))}},
		bson.D{{Key: "$unwind", Value: "$tags"}},
		bson.D{{Key: "$match", Value: bson.D{{Key: "tags.value", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$tags.key"}, {Key: "n", Value: bson.D{{Key: "$sum", Value: 1}}}}}},
	})
	if err != nil {
		return nil, fmt.Errorf("count context uses: %w", err)
	}
	var rows []struct {
		Key string `bson:"_id"`
		N   int64  `bson:"n"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("read context uses: %w", err)
	}
	for _, r := range rows {
		out[r.Key] = r.N
	}
	return out, nil
}

// denyScoped refuses registry edits to a token or session limited to areas:
// contexts and their tags are tenant-wide, and Merge rewrites tags on tasks
// of every area (HERO-332; same rule as gtd.SetTagHold).
func denyScoped(ctx context.Context) error {
	if areascope.From(ctx) != nil {
		return errx.Forbidden("this token or session is limited to some areas: it cannot merge, delete or redescribe contexts")
	}
	return nil
}
