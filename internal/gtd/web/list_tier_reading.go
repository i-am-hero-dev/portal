// Package web — list_tier_reading.go: a list narrowed by tier while the tier
// file of a project was never read, so its tier names are not known yet.
package web

import (
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
)

// checkOpen checks the tier a list is opened with. A name nobody knows passes in
// two cases, and the list says so: a project it could belong to is still being
// read, or it was saved in a perspective (see gone). Anything else is refused as
// always.
func (ix *tierIndex) checkOpen(f gtd.Filter) error {
	if ix != nil && tasktier.ValidName(f.Tier) && (f.TierSaved || len(ix.readingFor(f)) > 0) {
		return nil
	}
	return ix.validate(f.Tier)
}

// gone reports a saved tier that no project here has: the owner renamed it, the
// tier file cannot be read, or the first read did not bring it.
func (ix *tierIndex) gone(f gtd.Filter) bool {
	return ix != nil && f.TierSaved && ix.validate(f.Tier) != nil && len(ix.readingFor(f)) == 0
}

// checkSave checks the tier of a filter to be saved: a name nobody knows yet is
// not saved, because it could turn out to be none.
func (ix *tierIndex) checkSave(f gtd.Filter) error {
	err := ix.validate(f.Tier)
	if err != nil && ix.checkOpen(f) == nil {
		return errx.Validation(fmt.Sprintf("tier %q cannot be saved yet: the tier file of %s is being read; save the filter after that", f.Tier, projectKeys(ix.readingFor(f))))
	}
	return err
}

// readingFor are the projects a list narrowed to f.Tier may miss tasks of,
// because their tier file is being read: the ones the view has tasks of, or,
// when nobody knows the name, every one it could belong to.
func (ix *tierIndex) readingFor(f gtd.Filter) []*projectmodel.Project {
	if ix == nil || f.Tier == "" || f.Tier == tasktier.Unknown {
		return nil
	}
	var out []*projectmodel.Project
	for _, p := range ix.reading {
		if ix.listed[p.ID] || p.ID.Hex() == f.ProjectID {
			out = append(out, p)
		}
	}
	if len(out) == 0 && f.ProjectID == "" && !slices.Contains(ix.names, f.Tier) {
		return ix.reading
	}
	return out
}

// maxReadingKeys is how many projects the note names.
const maxReadingKeys = 3

// projectKeys is "ONE, TWO, THREE and 2 more".
func projectKeys(ps []*projectmodel.Project) string {
	keys := make([]string, 0, maxReadingKeys)
	for _, p := range ps[:min(len(ps), maxReadingKeys)] {
		keys = append(keys, p.Key)
	}
	out := strings.Join(keys, ", ")
	if more := len(ps) - len(keys); more > 0 {
		out += fmt.Sprintf(" and %d more", more)
	}
	return out
}
