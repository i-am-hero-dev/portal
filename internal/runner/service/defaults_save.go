package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/errx"
)

// ErrGoalRulesPerson: session rules steer every hosted agent of the project,
// so only a person changes them, and taking them away is a change too. Anyone
// else can save the other defaults with the rules as they are.
var ErrGoalRulesPerson = errx.Forbidden("only a signed-in member without an area limit can change session rules")

// ErrLendPerson: a token or a limited sign-in must not open somebody's GitHub
// connection to other people.
var ErrLendPerson = errx.Forbidden("only a signed-in member without an area limit can open their GitHub connection to others")

// CanLendGitHub returns ErrLendPerson to who may not open their connection.
func CanLendGitHub(ctx context.Context) error {
	if personOnly(ctx) != nil {
		return ErrLendPerson
	}
	return nil
}

// checkLent refuses repos newly opened to other members by who may not do it,
// and repos that are not the project's.
func (d *RunDefaults) checkLent(ctx context.Context, row *model.RunDefault, before []string) error {
	for _, repo := range row.LendRepos {
		if slices.Contains(before, repo) {
			continue
		}
		if err := CanLendGitHub(ctx); err != nil {
			return err
		}
		if err := d.checkRepo(ctx, row.ProjectID, repo); err != nil {
			return err
		}
	}
	return nil
}

func lowered(repos []string) []string {
	out := make([]string, 0, len(repos))
	for _, r := range repos {
		if r = strings.ToLower(strings.TrimSpace(r)); r != "" && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// saveTries is how often a save starts again because somebody else saved the
// same project's defaults in between.
const saveTries = 20

// save stores what the caller chose, row, over what is stored: the shared part
// and the caller's own. The other members' own parts stay. A change of danger
// mode is recorded. Only a signed-in person may save it as on, whatever it was
// before; turning it off is open to everyone who may save.
func (d *RunDefaults) save(ctx context.Context, row *model.RunDefault, c *model.DangerChoice) error {
	if row.Danger {
		if err := personOnly(ctx); err != nil {
			return err
		}
	}
	for range saveTries {
		old, err := d.store.ForProject(ctx, row.ProjectID)
		if errors.Is(err, storage.ErrNoRunDefault) {
			old, err = nil, nil
		}
		if err != nil {
			return err
		}
		if err = d.write(ctx, row, old, c); !errors.Is(err, storage.ErrDefaultChanged) {
			return err
		}
	}
	return errx.Conflict("somebody else is saving these run defaults; try again")
}

// write makes one try on top of old, nil for no row. storage.ErrDefaultChanged
// means that old is not the stored row any more and nothing was written, so
// what is checked and recorded here is true for the row that was replaced.
func (d *RunDefaults) write(ctx context.Context, row, old *model.RunDefault, c *model.DangerChoice) error {
	before := old
	if before == nil {
		before = &model.RunDefault{TenantID: row.TenantID}
	}
	if row.GoalRules != before.GoalRules && personOnly(ctx) != nil {
		return ErrGoalRulesPerson
	}
	if err := d.checkLent(ctx, row, before.For(caller(ctx)).LendRepos); err != nil {
		return err
	}
	next := row.StoredBy(caller(ctx), before)
	var err error
	switch {
	case !next.Empty():
		err = d.store.Replace(ctx, next, old)
	case old != nil:
		err = d.store.Delete(ctx, old)
	}
	if err != nil {
		return err
	}
	if d.repoChanged != nil && before.DefaultRepo != next.DefaultRepo {
		d.repoChanged(ctx, row.ProjectID)
	}
	if d.mergeOn != nil && next.AutoMerge {
		d.mergeOn(ctx, row.ProjectID)
	}
	if was := before.For(caller(ctx)).Danger; was != row.Danger {
		d.auditDanger(ctx, row.ProjectID.Hex(), dangerChange{Danger: was}, dangerChange{Danger: row.Danger, ProjectKey: row.ProjectKey, IP: c.IP, Device: c.Device})
	}
	return nil
}

// Clear removes the defaults saved under projectKey: the shared part and the
// caller's own. Another member's own part stays, or their runs would start
// without the approval rules they set. Unlike Set it does not need the project
// to exist: a deleted or renamed project must not leave an un-removable row.
func (d *RunDefaults) Clear(ctx context.Context, projectKey string, from model.DangerChoice) error {
	rows, err := d.store.List(ctx)
	if err != nil {
		return err
	}
	var ids []bson.ObjectID
	for _, r := range rows {
		if r.ProjectKey != projectKey {
			continue
		}
		// Asked for all rows first, so that a refusal removes nothing.
		if r.GoalRules != "" && personOnly(ctx) != nil {
			return ErrGoalRulesPerson
		}
		ids = append(ids, r.ProjectID)
	}
	for _, id := range ids {
		none := &model.RunDefault{TenantID: rows[0].TenantID, ProjectID: id, ProjectKey: projectKey}
		if err := d.save(ctx, none, &from); err != nil {
			return err
		}
	}
	return nil
}
