package demo

import (
	"maps"
	"slices"
)

// StartLimit is how many demo sessions one client address may start in a window.
const StartLimit = startLimit

// Wiped lists the collections a reset empties for the demo account.
func Wiped() []string { return slices.Clone(wiped) }

// OwnerFields names, per collection, the field that ties a row to the demo account.
func OwnerFields() map[string]string { return maps.Clone(ownerField) }
