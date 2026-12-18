package tasktier

// Staged is an actual-tier write that is prepared on the task in memory and
// stored by the task storage in the same update as the status change it
// belongs to. A hand-over must either store the move to review together with
// its pending mark, or neither: written apart, a failed status write left a
// pending actual with no read behind it and the earlier actual already gone.
type Staged struct {
	// Actual is the new value of the task's actual tier.
	Actual Actual
	// Change is the history entry that goes with it.
	Change Change
}
