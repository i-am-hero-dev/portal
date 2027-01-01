package proto

// Paths of the start handshake of a conflict-repair run. The runner sends the lease epoch
// it holds in LeaseHeader; the hub takes tenant and runner from the token.
const (
	// PathRepairStartFmt asks, right before the launch, whether the run may start.
	PathRepairStartFmt = "/api/runner/v1/runs/%s/repair/start"
	// PathRepairEndFmt stores that the run ended without a delivery (RepairEnd).
	PathRepairEndFmt = "/api/runner/v1/runs/%s/repair/end"
)

// RepairEnd is the body of PathRepairEndFmt.
type RepairEnd struct {
	Reason string `json:"reason"`
}

// RepairAnswer is the hub's answer to both: "ok", "refused" (start only: the grant is
// gone and the run was ended) or "stale_lease" (this lease is not the run's any more;
// nothing was written, the runner stops this attempt).
type RepairAnswer struct {
	Answer string `json:"answer"`
}
