package model

import "go.mongodb.org/mongo-driver/v2/bson"

// RepairPipeline is the pipeline of a conflict-repair run: an approved pull request in
// conflict, repaired on its own branch while its task stays in review. Only a runner that
// lists it is given such a run (the lease filters by pipeline), so an older binary never
// starts one as an ordinary task.
const RepairPipeline = "repair@v1"

// Terminal results of a repair run that the hub stores on the run.
const (
	// RepairRefused: the current owner of the lease asked to start and the task's grant
	// was gone (a claim, a hold or a move of the task before the start).
	RepairRefused = "refused"
	// RepairFailed: the run ended without a delivery, with the reason.
	RepairFailed = "failed"
)

// RepairRun is what a repair run is about. Repo, PR, Branch and Head are recorded when the
// run is made and never change; they are what the runner gets. Result is the terminal
// result the hub stored, written once under the lease of the runner that reported it
// (RunnerID and LeaseEpoch of the run say which); the runner never gets it.
type RepairRun struct {
	Repo   string `bson:"repo"             json:"repo"`
	PR     int    `bson:"pr"               json:"pr"`
	Branch string `bson:"branch"           json:"branch"`
	// Head is the approved commit the run was reserved at.
	Head   string `bson:"head"             json:"head"`
	Result string `bson:"result,omitempty" json:"-"`
	// Left: the run ended because the pull request had left Head; nothing was tried for it.
	Left bool `bson:"left,omitempty"   json:"-"`
}

// IsRepair reports whether r is a conflict-repair run.
func (r *Run) IsRepair() bool { return r.Repair != nil && r.Pipeline == RepairPipeline }

// RepairEndedBy reports whether result is the stored result of this repair run under the
// lease of runnerID at epoch: the write of an earlier try of the same request, whose answer
// was lost or after which the hand-over failed.
func (r *Run) RepairEndedBy(runnerID bson.ObjectID, epoch int64, result string) bool {
	return r.IsRepair() && r.Repair.Result == result && r.RunnerID != nil && *r.RunnerID == runnerID && r.LeaseEpoch == epoch
}
