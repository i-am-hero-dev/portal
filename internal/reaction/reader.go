package reaction

import (
	"context"
	"slices"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// A check is a review by whichever other model can do it: a hosted Codex session
// reads the work of Claude, like the one that start_review starts, and a hosted Claude
// session of another model reads the work of Codex in the same way. The record of the first one has the kind codex.

// readers turns the check in wanted into the kind that this commit gets. One that a
// record was made for keeps its kind, so a commit is not read twice when the answer
// of codex changes. codex says whether Codex can read the work.
func readers(wanted []want, all []Record, sha string, codex bool) []want {
	i := slices.IndexFunc(wanted, func(w want) bool { return w.Review == tasktier.ReviewCheck })
	if i < 0 || made(all, sha, tasktier.ReviewCheck) || (!codex && !made(all, sha, tasktier.ReviewCodex)) {
		return wanted
	}
	out := slices.Clone(wanted)
	check := out[i]
	n := slices.IndexFunc(out, func(w want) bool { return w.Review == tasktier.ReviewCodex })
	if n < 0 {
		out[i].Review, out[i].any = tasktier.ReviewCodex, true
		return out
	}
	// The tier's own codex review is the check too. As mere advice it asks no more of
	// the reviewer than the check does.
	out[n].any = out[n].Holds == tasktier.HoldsNone
	out[n].Holds = Strictest(out[n].Holds, check.Holds)
	return slices.Delete(out, i, i+1)
}

// withCheck adds a check when nothing in wanted reads the whole change.
func withCheck(wanted []want) []want {
	if slices.ContainsFunc(wanted, func(w want) bool { return w.Review != tasktier.ReviewSecurity }) {
		return wanted
	}
	return append(wanted, want{Reaction: tasktier.Reaction{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth}, source: SourceProject})
}

func made(all []Record, sha, kind string) bool {
	return slices.ContainsFunc(all, func(r Record) bool { return r.SHA == sha && r.Review == kind })
}

// isFor reports whether the record is the review that w asks for. all are the
// records of the task.
func (w *want) isFor(r *Record, all []Record) bool {
	return w.Review == r.Review || (w.Review == tasktier.ReviewCheck && r.Review == tasktier.ReviewCodex && !made(all, r.SHA, tasktier.ReviewCheck))
}

// codexReads asks whether Codex can read the work, only when a check is wanted.
func (p *Planner) codexReads(ctx context.Context, t *taskmodel.Task, person string, wanted []want) (bool, error) {
	if p.Codex == nil || !slices.ContainsFunc(wanted, func(w want) bool { return w.Review == tasktier.ReviewCheck }) {
		return false, nil
	}
	return p.Codex(ctx, t, person)
}
