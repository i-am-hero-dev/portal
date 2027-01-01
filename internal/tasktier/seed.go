package tasktier

// SeedReason marks the history entry of the tier that the security scan gives the task of
// a finding. It is how a write finds the seed again, also after the value changed.
const SeedReason = "a finding of the security scan"
