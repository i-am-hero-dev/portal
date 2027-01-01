package model

// The pace card of a project page marks a week whose repairs or taken-back tasks
// are over the project's limit. The owner sets the limits; these are the defaults
// and the bounds, so a typo cannot hide every mark or mark every week.
const (
	// DefaultPaceRepairsPct: more than half of the done tasks being repairs (bugs
	// or tasks opened again) is a week spent on fixing.
	DefaultPaceRepairsPct = 50
	// DefaultPaceTakenBack: more than two rollbacks and reopened tasks in a week.
	DefaultPaceTakenBack = 2
	// MaxPaceRepairsPct and MaxPaceTakenBack bound the setting; the least is 1.
	MaxPaceRepairsPct = 100
	MaxPaceTakenBack  = 50
)

// PaceLimits returns the limits that the pace card uses: the stored ones, or the
// defaults where none is set.
func (s Settings) PaceLimits() (repairsPct, takenBack int) {
	repairsPct, takenBack = s.PaceRepairsPct, s.PaceTakenBack
	if repairsPct == 0 {
		repairsPct = DefaultPaceRepairsPct
	}
	if takenBack == 0 {
		takenBack = DefaultPaceTakenBack
	}
	return repairsPct, takenBack
}
