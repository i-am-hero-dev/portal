package views

import (
	"fmt"

	"iamhero.dev/internal/project/model"
)

// PaceLimitsView is the data of the page where the owner sets the limits of the
// pace card. The fields hold the text as the inputs show it: "" is the default.
type PaceLimitsView struct {
	ProjectID   string
	ProjectName string
	RepairsPct  string
	TakenBack   string
	Error       string
	// Saved shows "Saved" after a successful save.
	Saved bool
}

// SavedAs says what was saved, for the status next to the button.
func (v PaceLimitsView) SavedAs() string {
	r, t := v.RepairsPct+" %", v.TakenBack
	if v.RepairsPct == "" {
		r = fmt.Sprintf("default (%d %%)", model.DefaultPaceRepairsPct)
	}
	if t == "" {
		t = fmt.Sprintf("default (%d)", model.DefaultPaceTakenBack)
	}
	return fmt.Sprintf("repairs %s · taken back %s", r, t)
}
