// Package views renders the tenant switcher.
package views

import "iamhero.dev/internal/tenants"

// chipName is the label of a tenant chip: the personal tenant reads
// "Personal" (its stored name is the same for everyone), a shared one by name.
func chipName(c tenants.Choice) string {
	if c.Personal {
		return "Personal"
	}
	return c.Name
}
