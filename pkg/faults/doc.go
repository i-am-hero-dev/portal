// Package faults makes a test's own calls fail in the ways that lose state: the
// other side did it but its answer never came (Transport, Mongo.LoseAnswer), one
// of several writes failed (Mongo.Fail), and the context ended after a step
// (CancelAfter). Only tests import it.
//
// A test then does what production does, runs the same thing again, and looks at
// what is there: done once, and recorded.
package faults

import "errors"

// ErrInjected is in every failure that this package makes.
var ErrInjected = errors.New("injected fault")
