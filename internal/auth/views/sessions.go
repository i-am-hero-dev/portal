package views

import "strconv"

func itoa(n int) string { return strconv.Itoa(n) }

// revokeConfirm is the confirm text of the Revoke button.
func revokeConfirm(label string, current bool) string {
	if current {
		return "End this session? You will be signed out here."
	}
	return "Sign out " + label + "? It loses access on its next request."
}
