package views

import (
	"fmt"
	"slices"

	"iamhero.dev/internal/runner/service"
)

// codexRoutine are the fields of a Codex request that do not change what is
// being allowed: ids, a clock, a parsed copy of the command and offers this
// page does not make. "reason" already stands above the fields.
var codexRoutine = []string{
	"approvalId", "availableDecisions", "commandActions", "environmentId", "itemId",
	"proposedExecpolicyAmendment", "proposedNetworkPolicyAmendments", "reason",
	"startedAtMs", "threadId", "turnId",
}

// input splits the arguments of a request into those a person decides by and
// the folded rest. Only known fields are folded: an unknown one may widen what
// is allowed, so it stays in sight.
func (d *ApprovalsData) input(c *service.ApprovalCard) (shown, folded []inputField) {
	all := approvalInput(c.Input)
	if !d.Codex {
		return all, nil
	}
	var first []inputField
	for _, f := range all {
		switch {
		case f.Name == "command":
			first = slices.Insert(first, 0, f)
		case f.Name == "cwd":
			first = append(first, inputField{Name: "folder", Value: f.Value})
		case slices.Contains(codexRoutine, f.Name), f.Value == "null", f.Name == "kind" && f.Value == "command":
			folded = append(folded, f)
		default:
			shown = append(shown, f)
		}
	}
	return append(first, shown...), folded
}

func foldedLabel(n int) string {
	if n == 1 {
		return "+1 more field"
	}
	return fmt.Sprintf("+%d more fields", n)
}
