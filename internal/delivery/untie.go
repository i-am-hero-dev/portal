package delivery

import (
	"context"
	"fmt"

	"iamhero.dev/internal/delivery/model"
)

// Untie takes the pull requests that are gone out of a record, through change, which
// saves what its function did and returns the record as it is then. A task that waited
// for one of them may be ready to close, and no event of its own comes any more, so
// looks is asked for it. Every step can be repeated: until the look is asked for the
// pull request stays in the record, as a closed one. looks may be nil.
func Untie(ctx context.Context, looks MergeLooks, gone func(*model.Delivery, *model.PR) bool, change func(func(*model.Delivery) bool) (*model.Delivery, error)) error {
	var left bool
	d, err := change(func(d *model.Delivery) (changed bool) {
		changed, left = d.Leave(func(p *model.PR) bool { return gone(d, p) })
		return changed
	})
	if err != nil {
		return err
	}
	if _, all := d.AllMerged(); left && all && looks != nil {
		if err = looks.Look(ctx, d.TaskID); err != nil {
			return fmt.Errorf("ask for a look at %s: %w", d.TaskKey, err)
		}
	}
	_, err = change(func(d *model.Delivery) bool { return d.Drop(func(p *model.PR) bool { return gone(d, p) }) })
	return err
}
