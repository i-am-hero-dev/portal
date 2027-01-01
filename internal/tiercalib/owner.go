package tiercalib

import (
	"iamhero.dev/internal/tasktier"
)

// change is one step of the owner on one task.
type change struct{ from, to Ref }

// ownerChanges walks a task's history and lists the owner's changes. From is
// what stood before: the owner's earlier value, else the prediction of that
// moment, else nothing. To is the new value, or cleared. A step that leaves
// the same tier in force is not a change. Ends are Refs, not names, so a tier
// that is itself called "none" or "cleared" is told from "nothing" and "cleared".
func ownerChanges(v *tasktier.Values) []change {
	var out []change
	owner, predicted := Ref{Kind: RefNone}, Ref{Kind: RefNone}
	ownerSet := false
	for i := range v.History {
		h := &v.History[i]
		ref := Ref{Kind: RefCleared}
		if len(h.Names) > 0 {
			ref = Ref{Kind: RefTier, Name: h.Names[0]}
		}
		switch h.Kind {
		case tasktier.KindPredicted:
			predicted = Ref{Kind: RefNone}
			if ref.Kind == RefTier {
				predicted = ref
			}
		case tasktier.KindOwner:
			from := predicted
			if ownerSet {
				from = owner
			}
			owner, ownerSet = ref, ref.Kind == RefTier
			if from != ref {
				out = append(out, change{from: from, to: ref})
			}
		}
	}
	return out
}
